package direct

import (
	"bytes"
	"context"
	"os"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func (d *Direct) readGuestInputs() (kernel, guestInit, cloudguest, recipient, caCerts []byte, mods map[string][]byte, err error) {
	if d.artifacts == nil || d.kernelAssets == nil || d.guestInitBin == "" {
		return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, nil, "local artifacts not loaded; call Create(ctx) first")
	}
	kernel, err = os.ReadFile(d.kernelAssets.KernelPath)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, err, "read guest kernel: %v", err)
	}
	guestInit, err = os.ReadFile(d.guestInitBin)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, err, "read guestinit: %v", err)
	}
	cloudguest, err = os.ReadFile(d.artifacts.Cloudguest)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, err, "read cloudguest: %v", err)
	}
	recipient, err = os.ReadFile(d.artifacts.Recipient)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, err, "read recipient: %v", err)
	}
	caCerts, err = os.ReadFile(d.artifacts.CACertificates)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, err, "read ca-certificates.crt: %v", err)
	}
	mods = make(map[string][]byte, len(eif.RequiredGuestModules))
	for _, spec := range eif.RequiredGuestModules {
		b, rErr := os.ReadFile(d.kernelAssets.Modules[spec.Name])
		if rErr != nil {
			return nil, nil, nil, nil, nil, nil, newErr(ErrDirect, rErr, "read guest module %s: %v", spec.Name, rErr)
		}
		mods[spec.Name] = b
	}
	return kernel, guestInit, cloudguest, recipient, caCerts, mods, nil
}

func (d *Direct) Prepare(ctx context.Context, vault, issuerHex string) (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.requireCreated(); err != nil {
		return nil, err
	}
	vault, err := ValidateVaultID(vault)
	if err != nil {
		return nil, err
	}
	issuerHex, err = ValidateIssuerHex(issuerHex)
	if err != nil {
		return nil, err
	}
	kernel, guestInit, cloudguest, recipient, caCerts, mods, err := d.readGuestInputs()
	if err != nil {
		return nil, err
	}

	initramfs, err := eif.BuildGuestInitramfs(eif.LegacyInitramfsConfig{
		Vault:           vault,
		IssuerHex:       issuerHex,
		GuestInitBytes:  guestInit,
		CloudguestBytes: cloudguest,
		RecipientBytes:  recipient,
		CACertsBytes:    caCerts,
		KernelModules:   mods,
	})
	if err != nil {
		return nil, newErr(ErrDirect, err, "build guest initramfs: %v", err)
	}
	matchedFlags := eif.MatchedFlagsForSandbox(d.cpuOvercommit)
	built, err := eif.Build(kernel, eif.DefaultGuestCmdline, [][]byte{initramfs}, eif.BuildOptions{
		MatchedFlags:  matchedFlags,
		ARM64:         true,
		DefaultMem:    uint64(d.guestMemMiB) * 1024 * 1024,
		DefaultCPUs:   uint64(d.guestVCPUCount),
		ImageName:     d.run + "-" + vault,
		KernelVersion: d.kernelAssets.KernelVersion,
	})
	if err != nil {
		return nil, newErr(ErrDirect, err, "build EIF: %v", err)
	}

	pcr0 := strings.ToLower(built.Measurements.PCR0)
	s3Key := d.imagesPrefix + "/" + vault + "-" + pcr0[:16] + ".eif"
	if _, err := d.s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(d.bucket),
		Key:    aws.String(s3Key),
		Body:   bytes.NewReader(built.Data),
	}); err != nil {
		return nil, newErr(ErrDirect, err, "upload EIF %s: %v", s3Key, err)
	}

	var pcr6 *string
	if built.Measurements.PCR6 != "" {
		v := strings.ToLower(built.Measurements.PCR6)
		pcr6 = &v
	}
	d.ledger.Prepared[vault] = PreparedVaultRecord{
		Vault:        vault,
		IssuerHex:    issuerHex,
		EIFS3Key:     s3Key,
		EIFSHA256:    built.SHA256,
		EIFSize:      len(built.Data),
		PCR0:         pcr0,
		PCR1:         strings.ToLower(built.Measurements.PCR1),
		PCR2:         strings.ToLower(built.Measurements.PCR2),
		PCR6:         pcr6,
		MatchedFlags: matchedFlags,
		Cmdline:      eif.DefaultGuestCmdline,
		MemSizeMiB:   d.guestMemMiB,
		VCPUCount:    d.guestVCPUCount,
	}
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return nil, newErr(ErrDirect, err, "save ledger: %v", err)
	}
	return map[string]string{"pcr0": pcr0}, nil
}

func (d *Direct) PreparePool(ctx context.Context, issuerHex string) (map[string]string, error) {
	return d.PreparePoolE2E(ctx, issuerHex, PoolE2EOptions{})
}

func (d *Direct) PreparePoolE2E(ctx context.Context, issuerHex string, e2eOpts PoolE2EOptions) (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.requireCreated(); err != nil {
		return nil, err
	}
	issuerHex, err := ValidatePooledIssuerHex(issuerHex)
	if err != nil {
		return nil, err
	}
	kernel, guestInit, cloudguest, recipient, caCerts, mods, err := d.readGuestInputs()
	if err != nil {
		return nil, err
	}

	initramfs, err := eif.BuildPooledGuestInitramfs(eif.PooledInitramfsConfig{
		IssuerHex:             issuerHex,
		PolicySignerHex:       e2eOpts.PolicySignerHex,
		DeliveryGatePubKeyHex: e2eOpts.DeliveryGatePubKeyHex,
		BundleDigest:          e2eOpts.BundleDigest,
		GuestInitBytes:        guestInit,
		CloudguestBytes:       cloudguest,
		RecipientBytes:        recipient,
		CACertsBytes:          caCerts,
		KernelModules:         mods,
	})
	if err != nil {
		return nil, newErr(ErrDirect, err, "build pooled initramfs: %v", err)
	}
	matchedFlags := eif.MatchedFlagsForSandbox(d.cpuOvercommit)
	built, err := eif.Build(kernel, eif.DefaultGuestCmdline, [][]byte{initramfs}, eif.BuildOptions{
		MatchedFlags:  matchedFlags,
		ARM64:         true,
		DefaultMem:    uint64(d.guestMemMiB) * 1024 * 1024,
		DefaultCPUs:   uint64(d.guestVCPUCount),
		ImageName:     d.run + "-pool",
		KernelVersion: d.kernelAssets.KernelVersion,
	})
	if err != nil {
		return nil, newErr(ErrDirect, err, "build pooled EIF: %v", err)
	}

	pcr0 := strings.ToLower(built.Measurements.PCR0)
	s3Key := d.imagesPrefix + "/pool-" + pcr0[:16] + ".eif"
	if _, err := d.s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(d.bucket),
		Key:    aws.String(s3Key),
		Body:   bytes.NewReader(built.Data),
	}); err != nil {
		return nil, newErr(ErrDirect, err, "upload pooled EIF %s: %v", s3Key, err)
	}

	var pcr6 *string
	if built.Measurements.PCR6 != "" {
		v := strings.ToLower(built.Measurements.PCR6)
		pcr6 = &v
	}
	d.ledger.PreparedPool = &PreparedPoolRecord{
		IssuerHex:             issuerHex,
		PolicySignerHex:       e2eOpts.PolicySignerHex,
		DeliveryGatePubKeyHex: e2eOpts.DeliveryGatePubKeyHex,
		BundleDigest:          e2eOpts.BundleDigest,
		EIFS3Key:              s3Key,
		EIFSHA256:             built.SHA256,
		EIFSize:               len(built.Data),
		PCR0:                  pcr0,
		PCR1:                  strings.ToLower(built.Measurements.PCR1),
		PCR2:                  strings.ToLower(built.Measurements.PCR2),
		PCR6:                  pcr6,
		MatchedFlags:          matchedFlags,
		Cmdline:               eif.DefaultGuestCmdline,
		MemSizeMiB:            d.guestMemMiB,
		VCPUCount:             d.guestVCPUCount,
	}
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return nil, newErr(ErrDirect, err, "save ledger: %v", err)
	}
	return map[string]string{"pcr0": pcr0}, nil
}
