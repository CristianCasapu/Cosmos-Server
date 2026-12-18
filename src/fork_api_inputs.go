package main

// Fork addition: four limits on what the API takes in.
//
//   - An API token in the address (?token=cosmos_...) is accepted when a
//     websocket is opened, which is what it exists for: a browser cannot send
//     a header there. Everywhere else a token belongs in the Authorization
//     header; an address ends up in histories, logs and the Referer of the
//     next page.
//   - The routes anyone can call without a session (login, register, password
//     reset, the second factor, sudo, the setup) read at most a few megabytes
//     of body. They read all of it into memory before looking at it.
//   - The OpenID routes (/oauth2/...) read at most 64 KiB of body. Their
//     forms are a few short fields. The OpenID library (fosite) decodes the
//     claims of a client_assertion before it checks anything, with go-jose v3,
//     whose JSON decoder recurses once per level of nesting and has no fix
//     (GO-2026-6812): one unauthenticated POST of about 9.4 MB of nested
//     brackets, within net/http's 10 MB form limit, exhausts the stack, which
//     ends the whole process. 64 KiB allows at most about 24 000 levels.
//   - The OpenID routes refuse a JWT whose header is more than 2 KiB. fosite
//     reads the header of a client_assertion, assertion, request or
//     id_token_hint with go-jose v3 before it checks anything, and go-jose v3
//     validates an RSA key embedded there ("jwk") with no bound on its size
//     (GO-2026-6810, no fix): a 44 KB header, within the body limit, takes
//     about 45 seconds of processor per request. Real headers name a key
//     ("kid"), they do not carry one; at 2 KiB a forged key costs about 10 ms
//     (150 ms at 4 KiB). The same fields in JSON form ({...}, the full JWS
//     serialization, which keeps a header outside the signed part) are
//     refused: fosite expects the compact form.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/azukaar/cosmos-server/src/utils"
	"github.com/gorilla/mux"
)

// the largest body the sign-in routes read
const maxSignInBody = 4 << 20

// the largest body the OpenID routes read (see above)
const maxOAuthBody = 64 << 10

// the largest JWT header the OpenID routes pass on, encoded (see above)
const maxJOSEHeader = 2 << 10

// the fields fosite reads as a JWT, with go-jose v3
var joseFields = map[string]bool{"client_assertion": true, "assertion": true, "request": true, "id_token_hint": true}

// tokenFromQuery is the hook of tokenMiddleware: the API token given in the
// address of a websocket request, "" otherwise.
func tokenFromQuery(r *http.Request) string {
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return ""
	}
	if token := r.URL.Query().Get("token"); strings.HasPrefix(token, utils.APITokenPrefix) {
		return token
	}
	return ""
}

// limitRequestBodies is the hook of InitServer for the sign-in router.
func limitRequestBodies(limit int64, routers ...*mux.Router) {
	for _, router := range routers {
		router.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Body != nil {
					r.Body = http.MaxBytesReader(w, r.Body, limit)
				}
				next.ServeHTTP(w, r)
			})
		})
	}
}

// guardOpenIDRoutes is the hook of InitServer for the OpenID routers: the
// body limit, then the JWT header limit on the address and the form.
func guardOpenIDRoutes(routers ...*mux.Router) {
	limitRequestBodies(maxOAuthBody, routers...)
	for _, router := range routers {
		router.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// fosite finds the form parsed. A body over the limit leaves it
				// empty, as fosite would, and fosite answers that.
				_ = r.ParseMultipartForm(maxOAuthBody)
				if field := oversizedJOSE(r.Form); field != "" {
					w.Header().Set("Content-Type", "application/json;charset=UTF-8")
					w.Header().Set("Cache-Control", "no-store")
					w.WriteHeader(http.StatusBadRequest)
					json.NewEncoder(w).Encode(map[string]string{"error": "invalid_request",
						"error_description": "The JWT in '" + field + "' is not accepted: it is not in compact form or its header is longer than 2 KiB."})
					return
				}
				next.ServeHTTP(w, r)
			})
		})
	}
}

// oversizedJOSE names the first field holding a JWT that go-jose v3 must not
// read (see above), "" if none. It looks at every field: a compact JWT in an
// unexpected one is just as cheap to check.
func oversizedJOSE(form url.Values) string {
	for name, values := range form {
		for _, v := range values {
			// go-jose v3 removes all white space before it parses
			v = strings.Map(func(c rune) rune {
				if unicode.IsSpace(c) {
					return -1
				}
				return c
			}, v)
			if joseFields[name] && strings.HasPrefix(v, "{") {
				return name
			}
			if header, rest, ok := strings.Cut(v, "."); ok && strings.Contains(rest, ".") && len(header) > maxJOSEHeader {
				return name
			}
		}
	}
	return ""
}
