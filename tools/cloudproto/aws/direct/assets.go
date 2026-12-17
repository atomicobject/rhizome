package direct

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
)

func moduleSourceDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Dir(file)
}

func (d *Direct) resolveBuildAssets(ctx context.Context) error {
	artifacts, err := ValidateLocalArtifacts(d.artifactsDir)
	if err != nil {
		return err
	}
	d.artifacts = &artifacts

	var kernelAssets eif.GuestKernelAssets
	if d.injectedKernelAssets != nil {
		kernelAssets = *d.injectedKernelAssets
	} else {
		staged := filepath.Join(d.artifactsDir, "guest-kernel")
		vmlinuz := filepath.Join(staged, "vmlinuz")
		modsDir := filepath.Join(staged, "modules")
		vInfo, vErr := os.Stat(vmlinuz)
		mInfo, mErr := os.Stat(modsDir)
		if vErr == nil && vInfo.Mode().IsRegular() && mErr == nil && mInfo.IsDir() {
			mods := make(map[string]string, len(eif.RequiredGuestModules))
			for _, spec := range eif.RequiredGuestModules {
				mods[spec.Name] = filepath.Join(modsDir, spec.Name)
			}
			kernelAssets = eif.GuestKernelAssets{
				KernelPath:    vmlinuz,
				Modules:       mods,
				KernelVersion: eif.AL2023KernelVersion,
			}
		} else {
			kernelAssets, err = eif.EnsureGuestKernelAssets(ctx, d.cacheDir)
			if err != nil {
				return newErr(ErrPreflight, err, "%s", err.Error())
			}
		}
	}
	if kernelAssets.KernelVersion == "" {
		kernelAssets.KernelVersion = eif.AL2023KernelVersion
	}
	if err := eif.ValidateGuestKernelAssets(kernelAssets); err != nil {
		return newErr(ErrPreflight, err, "%s", err.Error())
	}
	d.kernelAssets = &kernelAssets

	var fcTgz string
	if d.injectedFirecrackerTarball != "" {
		fcTgz = d.injectedFirecrackerTarball
	} else {
		candidate := filepath.Join(d.artifactsDir, "firecracker-"+eif.FirecrackerVersion+"-aarch64.tgz")
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() {
			fcTgz = candidate
		} else {
			fcTgz, err = eif.EnsureFirecrackerTarball(ctx, d.cacheDir)
			if err != nil {
				return newErr(ErrPreflight, err, "%s", err.Error())
			}
		}
	}
	if st, err := os.Stat(fcTgz); err != nil || !st.Mode().IsRegular() {
		return newErr(ErrPreflight, err, "Firecracker tarball missing at %s", fcTgz)
	}
	fcSHA, err := eif.SHA256File(fcTgz)
	if err != nil {
		return newErr(ErrPreflight, err, "hash Firecracker tarball: %v", err)
	}
	if fcSHA != d.expectedFirecrackerSHA256 {
		return newErr(
			ErrPreflight,
			nil,
			"Firecracker %s ARM64 tarball SHA-256 mismatch: expected %s, got %s",
			eif.FirecrackerVersion,
			d.expectedFirecrackerSHA256,
			fcSHA,
		)
	}
	d.firecrackerTarball = fcTgz

	var guestInit string
	if d.injectedGuestInitBin != "" {
		guestInit = d.injectedGuestInitBin
	} else {
		candidate := filepath.Join(d.artifactsDir, "guestinit")
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() {
			guestInit = candidate
		} else {
			guestInit, err = eif.CompileGuestInit(ctx, filepath.Join(moduleSourceDir(), "guestinit"), d.cacheDir)
			if err != nil {
				return newErr(ErrPreflight, err, "%s", err.Error())
			}
		}
	}
	if err := eif.ValidateStaticARM64ELF(guestInit, "guestinit"); err != nil {
		return newErr(ErrPreflight, err, "%s", err.Error())
	}
	d.guestInitBin = guestInit

	var hostAgent string
	if d.injectedHostAgentBin != "" {
		hostAgent = d.injectedHostAgentBin
	} else {
		candidate := filepath.Join(d.artifactsDir, "hostagent")
		if st, err := os.Stat(candidate); err == nil && st.Mode().IsRegular() {
			hostAgent = candidate
		} else {
			hostAgent, err = eif.CompileHostAgent(ctx, moduleSourceDir(), d.cacheDir)
			if err != nil {
				return newErr(ErrPreflight, err, "%s", err.Error())
			}
		}
	}
	if err := eif.ValidateStaticARM64ELF(hostAgent, "hostagent"); err != nil {
		return newErr(ErrPreflight, err, "%s", err.Error())
	}
	d.hostAgentBin = hostAgent
	return nil
}
