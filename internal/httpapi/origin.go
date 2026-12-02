package httpapi

import (
	"net/http"
	"strings"

	"github.com/Ulzuhan/tabup/internal/config"
)

// isSameOriginMutation is isSameOriginMutation() of src/lib/request-origin.ts:
// refuses browser mutations initiated by another origin. Routes that write
// without reading a JSON body (logout, invite, trip DELETE, receipt upload)
// need it, because the application/json requirement does not cover them.
//
//  1. Fetch Metadata first: two subdomains of one domain are "same-site" to
//     the browser and the cookie travels, so only same-origin or none (a
//     typed navigation) pass.
//  2. No Origin: no browser behind it, so no foreign cookie to abuse (curl,
//     the suites).
//  3. Otherwise the Origin must equal scheme://host, where host is
//     TABUP_PUBLIC_HOST or the Host header — never X-Forwarded-Host, which
//     the caller can write and the tunnel does not replace.
func (s *Server) isSameOriginMutation(r *http.Request) bool {
	site := strings.Join(r.Header.Values("Sec-Fetch-Site"), ", ")
	if site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := strings.Join(r.Header.Values("Origin"), ", ")
	if origin == "" {
		return true
	}
	host := s.cfg.PublicHost
	if host == "" {
		host = r.Host
	}
	if host == "" {
		return false
	}
	parsed := config.Origin(origin)
	if parsed == "" {
		return false
	}
	return parsed == requestScheme(r)+"://"+host
}

// requestScheme is the protocol Next gave the request URL: https when
// X-Forwarded-Proto contains "https", or, with no such header, when the
// connection itself is TLS.
func requestScheme(r *http.Request) string {
	if xfp, ok := r.Header["X-Forwarded-Proto"]; ok {
		if strings.Contains(strings.Join(xfp, ", "), "https") {
			return "https"
		}
		return "http"
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func originOrEmpty(raw string) string {
	if raw == "" {
		return ""
	}
	return config.Origin(raw)
}
