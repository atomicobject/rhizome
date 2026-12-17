package direct

import "strings"

func ParseNetworkConfig(raw map[string]string) (NetworkConfig, error) {
	if raw == nil {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network must not be nil")
	}
	var missing []string
	for _, k := range RequiredNetworkKeys {
		if _, ok := raw[k]; !ok {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network missing required keys: %s", strings.Join(missing, ", "))
	}
	vals := make(map[string]string, len(RequiredNetworkKeys))
	for _, k := range RequiredNetworkKeys {
		v := strings.TrimSpace(raw[k])
		if v == "" {
			return NetworkConfig{}, newErr(ErrInvalid, nil, "network[%q] must be a non-empty string", k)
		}
		vals[k] = v
	}
	if !strings.HasPrefix(vals["VpcId"], "vpc-") {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network['VpcId'] must start with 'vpc-', got %q", vals["VpcId"])
	}
	if !strings.HasPrefix(vals["HostSubnet"], "subnet-") {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network['HostSubnet'] must start with 'subnet-', got %q", vals["HostSubnet"])
	}
	if !strings.HasPrefix(vals["TaskSubnet"], "subnet-") {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network['TaskSubnet'] must start with 'subnet-', got %q", vals["TaskSubnet"])
	}
	if !strings.HasPrefix(vals["SecurityGroup"], "sg-") {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network['SecurityGroup'] must start with 'sg-', got %q", vals["SecurityGroup"])
	}
	if vals["HostSubnet"] == vals["TaskSubnet"] {
		return NetworkConfig{}, newErr(ErrInvalid, nil, "network['HostSubnet'] and network['TaskSubnet'] must be distinct")
	}
	return NetworkConfig{
		VpcID:         vals["VpcId"],
		HostSubnet:    vals["HostSubnet"],
		TaskSubnet:    vals["TaskSubnet"],
		SecurityGroup: vals["SecurityGroup"],
	}, nil
}

func ValidateRunID(run string) (string, error) {
	if !runIDRe.MatchString(run) {
		return "", newErr(ErrInvalid, nil, "run must match rzm-<12 lower hex>, got %q", run)
	}
	return run, nil
}

func ValidateAccountID(account string) (string, error) {
	if !accountRe.MatchString(account) {
		return "", newErr(ErrInvalid, nil, "account must be a 12-digit AWS account ID, got %q", account)
	}
	return account, nil
}

func ValidateBucket(bucket string) (string, error) {
	if !bucketRe.MatchString(bucket) {
		return "", newErr(ErrInvalid, nil, "invalid S3 bucket name: %q", bucket)
	}
	return bucket, nil
}

func ValidateVaultID(vault string) (string, error) {
	if !vaultRe.MatchString(vault) {
		return "", newErr(ErrInvalid, nil, "invalid vault id: %q", vault)
	}
	return vault, nil
}

func ValidateIssuerHex(issuerHex string) (string, error) {
	if !lowerHexRe.MatchString(issuerHex) || len(issuerHex)%2 != 0 {
		return "", newErr(ErrInvalid, nil, "issuer_hex must be non-empty even-length lowercase hex")
	}
	return issuerHex, nil
}

func ValidatePooledIssuerHex(issuerHex string) (string, error) {
	if !hex64Re.MatchString(issuerHex) {
		return "", newErr(ErrInvalid, nil, "pooled issuer_hex must be 64 lowercase hex characters")
	}
	return issuerHex, nil
}

func ComputeMempoolMiB(hostMemoryMiB, guestMemMiB int) (int, error) {
	minNeeded := guestMemMiB + ControlPageMiB + VsockDMBMiB
	parentReserve := hostMemoryMiB / 4
	if parentReserve < 1536 {
		parentReserve = 1536
	}
	available := hostMemoryMiB - parentReserve
	aligned := (available / 128) * 128
	if aligned < minNeeded {
		return 0, newErr(
			ErrPreflight,
			nil,
			"host memory %d MiB leaves %d MiB mempool after %d MiB parent reserve, below required %d MiB",
			hostMemoryMiB,
			aligned,
			parentReserve,
			minNeeded,
		)
	}
	return aligned, nil
}
