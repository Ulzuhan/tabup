package push

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var dottedIPv4 = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

// EndpointProblem is pushEndpointProblem(): why a subscription endpoint is
// not a place this server should call, or "" when it is. The endpoint becomes
// an outgoing request whose destination the subscriber chose, so it must be
// https on a public host name: not an IP literal, not localhost or .local, not
// a bare name that only resolves inside this network.
//
// Go's URL parser is not WHATWG's, so two things it would let through are
// closed explicitly: a host whose last label is a number (WHATWG reads
// "127.1" or "0x7f.1" as an IPv4 address, which Node then refused as one),
// and a non-ASCII host (WHATWG would map it through IDNA first, and no
// browser vendor's push service has one).
func EndpointProblem(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Opaque != "" {
		return "not_a_url"
	}
	if strings.ToLower(u.Scheme) != "https" {
		return "not_https"
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return "not_a_url"
	}
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 {
			return "not_a_url"
		}
	}
	if dottedIPv4.MatchString(host) || strings.Contains(host, ":") || endsInANumber(host) {
		return "host_is_an_ip"
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return "host_is_local"
	}
	if !strings.Contains(host, ".") {
		return "host_is_internal"
	}
	return ""
}

// endsInANumber is the WHATWG host parser's "ends in a number" check: such a
// host is parsed as an IPv4 address (or rejected), never used as a name.
func endsInANumber(host string) bool {
	parts := strings.Split(host, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last == "" {
		return false
	}
	if strings.Trim(last, "0123456789") == "" {
		return true
	}
	if strings.HasPrefix(last, "0x") || strings.HasPrefix(last, "0X") {
		if _, err := strconv.ParseUint("0"+last[2:], 16, 64); err == nil {
			return true
		}
	}
	return false
}
