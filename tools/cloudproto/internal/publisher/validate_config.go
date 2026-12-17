package publisher

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func validateLocalDirArg(raw, name string, mustExist bool) (string, error) {
	if raw == "" || strings.ContainsAny(raw, "\x00\n\r") {
		return "", fmt.Errorf("%w: invalid %s path", ErrUnsafeConfig, name)
	}
	if strings.HasPrefix(raw, "-") || strings.Contains(raw, "://") {
		return "", fmt.Errorf("%w: %s must be a local path, not a URL or flag", ErrUnsafeConfig, name)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("%w: resolve %s path: %v", ErrUnsafeConfig, name, err)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: stat %s: %v", ErrUnsafeConfig, name, err)
		}
		if mustExist {
			return "", fmt.Errorf("%w: %s does not exist", ErrUnsafeConfig, name)
		}
	} else {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: %s must not be a symlink", ErrUnsafeConfig, name)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%w: %s must be a directory", ErrUnsafeConfig, name)
		}
	}
	resolved, err := evalSymlinksPreserveMissing(abs)
	if err != nil {
		return "", fmt.Errorf("%w: resolve %s: %v", ErrUnsafeConfig, name, err)
	}
	return resolved, nil
}

func evalSymlinksPreserveMissing(p string) (string, error) {
	clean := filepath.Clean(p)
	var tail []string
	cur := clean
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func pathsOverlap(a, b string) bool {
	ra, err := evalSymlinksPreserveMissing(a)
	if err != nil {
		ra = filepath.Clean(a)
	}
	rb, err := evalSymlinksPreserveMissing(b)
	if err != nil {
		rb = filepath.Clean(b)
	}
	return isSameOrInside(ra, rb) || isSameOrInside(rb, ra)
}

func isSameOrInside(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func isGitFalse(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "false", "no", "off", "0":
		return true
	default:
		return false
	}
}

func validateLocalGitConfig(rawConfigZ []byte, expectedOrigin, expectedHooksDir string) error {
	records := bytes.Split(rawConfigZ, []byte{0})
	if len(records) > 0 && len(records[len(records)-1]) == 0 {
		records = records[:len(records)-1]
	}

	var originURLs []string
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		keyBytes, valBytes, hasSep := bytes.Cut(rec, []byte{'\n'})
		if !utf8.Valid(keyBytes) || (hasSep && !utf8.Valid(valBytes)) {
			return fmt.Errorf("%w: non-UTF-8 entry in local git config", ErrUnsafeConfig)
		}
		key := string(keyBytes)
		val := ""
		if hasSep {
			val = string(valBytes)
		}
		parts := strings.Split(key, ".")
		section := strings.ToLower(parts[0])
		varName := ""
		if len(parts) > 1 {
			varName = strings.ToLower(parts[len(parts)-1])
		}
		keyLower := section + "." + varName
		if len(parts) > 2 {
			keyLower = section + "." + strings.Join(parts[1:len(parts)-1], ".") + "." + varName
		}

		switch section {
		case "filter", "include", "includeif", "alias", "uploadpack", "url", "http", "ssh":
			return fmt.Errorf("%w: forbidden local git config key: %s", ErrUnsafeConfig, key)
		case "credential":
			if keyLower != "credential.helper" || val != "" {
				return fmt.Errorf("%w: forbidden credential config key: %s", ErrUnsafeConfig, key)
			}
		case "diff":
			if varName == "external" || varName == "command" || varName == "textconv" {
				return fmt.Errorf("%w: forbidden diff driver config key: %s", ErrUnsafeConfig, key)
			}
		case "merge":
			if varName == "driver" {
				return fmt.Errorf("%w: forbidden merge driver config key: %s", ErrUnsafeConfig, key)
			}
		case "submodule":
			if keyLower != "submodule.recurse" || !isGitFalse(val) {
				return fmt.Errorf("%w: forbidden submodule config key: %s", ErrUnsafeConfig, key)
			}
		case "protocol":
			if keyLower == "protocol.allow" && strings.EqualFold(val, "never") {
				continue
			}
			if keyLower == "protocol.file.allow" && strings.EqualFold(val, "always") {
				continue
			}
			return fmt.Errorf("%w: forbidden protocol config key: %s", ErrUnsafeConfig, key)
		case "remote":
			if varName == "uploadpack" || varName == "receivepack" || varName == "proxy" {
				return fmt.Errorf("%w: forbidden remote helper config key: %s", ErrUnsafeConfig, key)
			}
			if len(parts) == 3 && parts[1] == "origin" && varName == "url" {
				originURLs = append(originURLs, val)
			}
		case "core":
			switch varName {
			case "hookspath":
				if val != expectedHooksDir && val != os.DevNull {
					return fmt.Errorf("%w: untrusted core.hooksPath", ErrUnsafeConfig)
				}
			case "fsmonitor":
				if !isGitFalse(val) {
					return fmt.Errorf("%w: core.fsmonitor must be disabled", ErrUnsafeConfig)
				}
			case "symlinks":
				if !isGitFalse(val) {
					return fmt.Errorf("%w: core.symlinks must be disabled", ErrUnsafeConfig)
				}
			case "sshcommand", "askpass", "gitproxy":
				return fmt.Errorf("%w: forbidden core config key: %s", ErrUnsafeConfig, key)
			case "attributesfile", "excludesfile":
				if val != os.DevNull {
					return fmt.Errorf("%w: forbidden core config key: %s", ErrUnsafeConfig, key)
				}
			case "pager":
				if val != "cat" {
					return fmt.Errorf("%w: forbidden core.pager", ErrUnsafeConfig)
				}
			case "editor":
				if !strings.HasSuffix(val, "/false") && val != "false" {
					return fmt.Errorf("%w: forbidden core.editor", ErrUnsafeConfig)
				}
			}
		}
	}

	if len(originURLs) != 1 {
		return fmt.Errorf("%w: expected exactly one remote.origin.url, found %d", ErrUnsafeConfig, len(originURLs))
	}
	url := originURLs[0]
	if strings.HasPrefix(url, "-") || strings.Contains(url, "://") {
		return fmt.Errorf("%w: remote.origin.url must be local path", ErrUnsafeConfig)
	}
	resolved, err := evalSymlinksPreserveMissing(url)
	if err != nil || resolved != expectedOrigin {
		return fmt.Errorf("%w: remote.origin.url mismatch", ErrUnsafeConfig)
	}
	return nil
}
