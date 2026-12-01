package library

import (
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeURL changes only known equivalents. Query order, path case, escaped
// paths and fragments remain significant. It never derives URLs from IP rules.
func NormalizeURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) == 0 || len(value) > MaxURLBytes || !utf8.ValidString(value) {
		return "", ErrInvalid
	}
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("\\\"<>`^{}|", r) {
			return "", ErrInvalid
		}
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", ErrInvalid
	}
	if _, err := url.QueryUnescape(u.RawQuery); err != nil {
		return "", ErrInvalid
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.HasSuffix(u.Host, ":") {
		return "", ErrInvalid
	}
	host := strings.ToLower(u.Hostname())
	if strings.ContainsAny(host, "%/?#@") {
		return "", ErrInvalid
	}
	if strings.Contains(host, ":") {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" {
			return "", ErrInvalid
		}
	} else {
		for _, r := range host {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '-' && r != '_' {
				return "", ErrInvalid
			}
		}
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", ErrInvalid
		}
		port = strconv.Itoa(n)
		if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
			port = ""
		}
	}
	u.Host = host
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	if u.Path == "" {
		u.Path = "/"
	}
	result := u.String()
	if len(result) > MaxURLBytes {
		return "", ErrLimit
	}
	return result, nil
}

func PublishedWebURL(candidates ...string) string {
	for _, candidate := range candidates {
		value := strings.TrimSpace(candidate)
		if !strings.Contains(value, "://") {
			continue
		}
		if normalized, err := NormalizeURL(value); err == nil {
			return normalized
		}
	}
	return ""
}
