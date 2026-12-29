package web

import (
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

func viewerDocumentCSP(grant htmlViewerGrant) string {
	connectSrc := "'self' https: data: blob:"
	if origin, ok := grant.validatedConnectOrigin(); ok {
		connectSrc = "'self' " + origin + " https: data: blob:"
	}
	return "sandbox allow-scripts; default-src 'self' https: data: blob:; " +
		"connect-src " + connectSrc + "; img-src 'self' https: data: blob:; " +
		"font-src 'self' https: data:; style-src 'self' https: 'unsafe-inline'; " +
		"script-src 'self' https: 'unsafe-inline' 'unsafe-eval' blob:; " +
		"frame-ancestors " + grant.appOrigin
}

func (g htmlViewerGrant) validatedConnectOrigin() (string, bool) {
	scheme := strings.ToLower(strings.TrimSpace(g.scheme))
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.TrimSpace(g.host)
	if host == "" || strings.ContainsAny(host, "* \t\r\n;,/\\?#@") {
		return "", false
	}
	parsed, err := url.Parse(scheme + "://" + host)
	if err != nil || !validHTTPOrigin(parsed) {
		return "", false
	}
	hostname := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if !validDNSName(hostname) || isLoopbackHostname(hostname) || net.ParseIP(hostname) != nil {
		return "", false
	}
	if g.id == "" || !slices.Contains(strings.Split(hostname, "."), strings.ToLower(g.id)) {
		return "", false
	}
	canonicalHost := hostname
	if port := parsed.Port(); port != "" {
		if !validPortNumber(port) {
			return "", false
		}
		canonicalHost = net.JoinHostPort(hostname, port)
	} else if strings.Contains(parsed.Host, ":") {
		return "", false
	}
	appOrigin := strings.TrimSpace(g.appOrigin)
	appParsed, appErr := url.Parse(appOrigin)
	if appErr != nil || !validHTTPOrigin(appParsed) {
		return "", false
	}
	canonicalURL := &url.URL{Scheme: scheme, Host: canonicalHost}
	if sameWebOrigin(canonicalURL, appParsed) {
		return "", false
	}
	return canonicalURL.String(), true
}

func validPortNumber(port string) bool {
	if port == "" {
		return false
	}
	value, err := strconv.Atoi(port)
	return err == nil && value >= 1 && value <= 65535 && strconv.Itoa(value) == port
}

func validDNSName(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
	}
	return true
}
