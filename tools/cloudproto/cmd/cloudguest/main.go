package main

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const liveRecipientPath = "/recipient"

var errUsage = errors.New("usage: cloudguest (--vault ID | --pooled) --issuer HEX")

type guestOptions struct {
	recipientPath string
	verifyScratch func(string) error
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	err := runGuest(ctx, os.Args[1:], os.Stdin, os.Stdout, guestOptions{
		recipientPath: liveRecipientPath,
		verifyScratch: confidential.VerifyScratch,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func runGuest(ctx context.Context, args []string, in io.Reader, out io.Writer, opts guestOptions) error {
	fs := flag.NewFlagSet("cloudguest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var vault, issuerHex, policySignerHex, deliveryGatePubHex, bundleDigest string
	var pooled bool
	fs.StringVar(&vault, "vault", "", "measured vault ID")
	fs.BoolVar(&pooled, "pooled", false, "pooled prebooted v2 guest mode")
	fs.StringVar(&issuerHex, "issuer", "", "measured issuer Ed25519 public key hex")
	fs.StringVar(&policySignerHex, "policy-signer", "", "measured E2E policy Ed25519 public key hex")
	fs.StringVar(&deliveryGatePubHex, "delivery-gate-pubkey", "", "measured E2E delivery gate uncompressed P-256 public key hex")
	fs.StringVar(&bundleDigest, "bundle-digest", "", "measured browser E2E bundle digest")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%w: unexpected positional arguments", errUsage)
	}
	hasE2E := policySignerHex != "" || deliveryGatePubHex != "" || bundleDigest != ""
	var (
		policySigner       ed25519.PublicKey
		deliveryGatePubKey *ecdh.PublicKey
	)
	if pooled {
		if vault != "" {
			return fmt.Errorf("%w: --vault cannot be combined with --pooled", errUsage)
		}
		if hasE2E {
			var err error
			policySigner, err = readerwire.ParseIssuerPublicKeyHex(policySignerHex)
			if err != nil {
				return fmt.Errorf("%w: invalid --policy-signer", errUsage)
			}
			gateRaw, err := hex.DecodeString(deliveryGatePubHex)
			if err != nil {
				return fmt.Errorf("%w: invalid --delivery-gate-pubkey", errUsage)
			}
			deliveryGatePubKey, err = readerwire.ParseP256ECDHPublicKeyRaw(gateRaw)
			if err != nil {
				return fmt.Errorf("%w: invalid --delivery-gate-pubkey", errUsage)
			}
			if err := readerwire.ValidateToken(bundleDigest); err != nil {
				return fmt.Errorf("%w: invalid --bundle-digest", errUsage)
			}
		}
	} else {
		if hasE2E {
			return fmt.Errorf("%w: E2E flags require --pooled", errUsage)
		}
		if err := readerwire.ValidateLabel(vault); err != nil {
			return fmt.Errorf("%w: invalid --vault", errUsage)
		}
	}
	issuerPub, err := readerwire.ParseIssuerPublicKeyHex(issuerHex)
	if err != nil {
		return fmt.Errorf("%w: invalid --issuer", errUsage)
	}

	tmpDir := os.Getenv("TMPDIR")
	verifyScratch := opts.verifyScratch
	if verifyScratch == nil {
		verifyScratch = confidential.VerifyScratch
	}
	if err := verifyScratch(tmpDir); err != nil {
		return fmt.Errorf("cloudguest: scratch verification failed: %w", err)
	}
	if err := confidential.ConfigureSQLiteScratchEnv(tmpDir); err != nil {
		return fmt.Errorf("cloudguest: configure sqlite scratch: %w", err)
	}

	recipientPath := opts.recipientPath
	if recipientPath == "" {
		recipientPath = liveRecipientPath
	}

	if pooled {
		recipient, err := confidential.StartPooledProcessRecipient(recipientPath)
		if err != nil {
			return fmt.Errorf("cloudguest: start pooled recipient helper: %w", err)
		}
		guest, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
			Issuer:             issuerPub,
			Recipient:          recipient,
			TmpDir:             tmpDir,
			VerifyScratch:      verifyScratch,
			PolicySigner:       policySigner,
			DeliveryGatePubKey: deliveryGatePubKey,
			BundleDigest:       bundleDigest,
		})
		if err != nil {
			_ = recipient.Close()
			return fmt.Errorf("cloudguest: init pooled guest: %w", err)
		}
		return guest.ServeStdio(ctx, in, out)
	}

	recipient, err := confidential.StartProcessRecipient(recipientPath)
	if err != nil {
		return fmt.Errorf("cloudguest: start recipient helper: %w", err)
	}

	guest, err := confidential.NewGuest(confidential.GuestConfig{
		Vault:         vault,
		Issuer:        issuerPub,
		Recipient:     recipient,
		TmpDir:        tmpDir,
		VerifyScratch: verifyScratch,
	})
	if err != nil {
		_ = recipient.Close()
		return fmt.Errorf("cloudguest: init guest: %w", err)
	}

	return guest.ServeStdio(ctx, in, out)
}
