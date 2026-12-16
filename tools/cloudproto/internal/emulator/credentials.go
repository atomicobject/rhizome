package emulator

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const objectKeyHexLen = 64

type startupInfo struct {
	Message        string `json:"message"`
	EndpointURL    string `json:"endpoint_url"`
	HealthCheckURL string `json:"health_check_url"`
	CAFile         string `json:"ca_file"`
	ConfigFile     string `json:"config_file"`
}

func parseStartupLine(line []byte) (startupInfo, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return startupInfo{}, false
	}
	var info startupInfo
	if err := json.Unmarshal(trimmed, &info); err != nil {
		return startupInfo{}, false
	}
	if info.Message != "emulator server information" {
		return startupInfo{}, false
	}
	return info, true
}

func parseCredentialsINI(data []byte) (accessKeyID, secretAccessKey string, err error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	inDefault := false
	seenSection := false

	var fallbackKey, fallbackSecret string

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := strings.TrimSpace(line[1 : len(line)-1])
			seenSection = true
			inDefault = section == "default"
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		switch key {
		case "aws_access_key_id":
			if inDefault || !seenSection {
				accessKeyID = val
			} else if fallbackKey == "" {
				fallbackKey = val
			}
		case "aws_secret_access_key":
			if inDefault || !seenSection {
				secretAccessKey = val
			} else if fallbackSecret == "" {
				fallbackSecret = val
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", "", errors.New("emulator credentials file could not be read")
	}
	if accessKeyID == "" {
		accessKeyID = fallbackKey
	}
	if secretAccessKey == "" {
		secretAccessKey = fallbackSecret
	}
	if accessKeyID == "" || secretAccessKey == "" {
		return "", "", errors.New("emulator credentials file is missing required keys")
	}
	return accessKeyID, secretAccessKey, nil
}

func isPortConflictOutput(output string) bool {
	lower := strings.ToLower(output)
	patterns := []string{
		"port is already allocated",
		"address already in use",
		"failed to bind port",
		"ports are not available",
	}
	for _, p := range patterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

func validateObjectKey(key string) error {
	if len(key) != objectKeyHexLen {
		return fmt.Errorf("emulator: key must be %d lowercase hex characters", objectKeyHexLen)
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isDigit := c >= '0' && c <= '9'
		isHex := c >= 'a' && c <= 'f'
		if !isDigit && !isHex {
			return fmt.Errorf("emulator: key must be %d lowercase hex characters", objectKeyHexLen)
		}
	}
	return nil
}

func validateCiphertext(ciphertext []byte) error {
	if len(ciphertext) > MaxCiphertextBytes {
		return fmt.Errorf("emulator: ciphertext exceeds maximum size of %d bytes", MaxCiphertextBytes)
	}
	return nil
}

func scrubSecrets(msg string, secrets ...string) string {
	out := msg
	for _, s := range secrets {
		if s != "" {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}
