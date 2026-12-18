package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/azukaar/cosmos-server/src/utils"
	"github.com/gorilla/mux"
	"github.com/ory/fosite"
	"github.com/ory/fosite/compose"
	"github.com/ory/fosite/handler/openid"
	"github.com/ory/fosite/storage"
)

// Fork addition: tests of fork_api_inputs.go.

func TestTokenInTheAddressIsForWebsocketsOnly(t *testing.T) {
	const token = "cosmos_0123456789abcdef0123456789abcdef"
	sum := sha256.Sum256([]byte(token))
	prev := utils.GetBaseMainConfig()
	config := utils.Config{}
	config.HTTPConfig.Hostname = "cosmos.example.com"
	config.APITokens = map[string]utils.APITokenConfig{
		"ci": {Name: "ci", Owner: "admin", TokenHash: hex.EncodeToString(sum[:]), Permissions: []utils.Permission{utils.PERM_ADMIN}},
	}
	utils.LoadBaseMainConfig(config)
	t.Cleanup(func() { utils.LoadBaseMainConfig(prev) })
	// the token's owner must exist (fork_token_owner.go)
	prevFolder := utils.CONFIGFOLDER
	utils.CONFIGFOLDER = t.TempDir() + "/"
	if err := utils.InitStore(); err != nil {
		t.Fatal("InitStore:", err)
	}
	t.Cleanup(func() { utils.CloseStore(); utils.CONFIGFOLDER = prevFolder })
	if err := utils.CreateUser(utils.User{Nickname: "admin", Password: "x", Role: utils.ADMIN}); err != nil {
		t.Fatal(err)
	}

	as := func(target string, headers map[string]string) string {
		who := "nobody"
		handler := tokenMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth := utils.GetAuthContext(r); auth.APIToken != nil {
				who = "token " + auth.APIToken.Name
			}
		}))
		req := httptest.NewRequest("GET", "https://cosmos.example.com"+target, nil)
		req.Host = "cosmos.example.com"
		req.RemoteAddr = "192.168.1.20:50000"
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
		return who
	}

	if who := as("/cosmos/api/terminal/bash?token="+token, map[string]string{"Upgrade": "websocket", "Connection": "Upgrade"}); who != "token ci" {
		t.Errorf("a websocket with the token in its address is %s, want the token", who)
	}
	if who := as("/cosmos/api/config", map[string]string{"Authorization": "Bearer " + token}); who != "token ci" {
		t.Errorf("the token in the Authorization header is %s, want the token", who)
	}
	if who := as("/cosmos/api/config?token="+token, nil); who != "nobody" {
		t.Errorf("a plain request with the token in its address is %s, want nobody", who)
	}
	if who := as("/cosmos/api/restart?token="+token, map[string]string{"Sec-Fetch-Mode": "navigate"}); who != "nobody" {
		t.Errorf("a link with the token in its address is %s, want nobody", who)
	}
}

func TestSignInRoutesReadABoundedBody(t *testing.T) {
	router := mux.NewRouter()
	strict := router.PathPrefix("/cosmos").Subrouter()
	limitRequestBodies(1024, strict)
	read, failed := 0, false
	strict.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		read, failed = len(data), err != nil
	})

	post := func(size int) {
		req := httptest.NewRequest("POST", "https://cosmos.example.com/cosmos/api/login", strings.NewReader(strings.Repeat("a", size)))
		router.ServeHTTP(httptest.NewRecorder(), req)
	}
	post(900)
	if read != 900 || failed {
		t.Errorf("a body within the limit: %d bytes read, failed %v", read, failed)
	}
	post(50000)
	if read > 1024 || !failed {
		t.Errorf("a body over the limit: %d bytes read, failed %v", read, failed)
	}
}

// nestedAssertion is a client_assertion whose claims are {"x":[[[...]]]} nested
// depth deep, with a signature nobody checks before the claims are decoded.
func nestedAssertion(depth int) string {
	claims := `{"x":` + strings.Repeat("[", depth) + strings.Repeat("]", depth) + `}`
	return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".c2ln"
}

// The OpenID token route, composed like the server's (all of fosite's handlers),
// behind the body limit: a client_assertion of about 9.4 MB of nested brackets,
// which ends the whole process without the limit (go-jose v3, GO-2026-6812),
// is refused, and an ordinary form still reaches fosite.
func TestOpenIDRoutesReadABoundedBody(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := compose.ComposeAllEnabled(&fosite.Config{GlobalSecret: []byte("0123456789abcdef0123456789abcdef")}, storage.NewMemoryStore(), key)

	router := mux.NewRouter()
	userRouter := router.PathPrefix("/oauth2").Subrouter()
	serverRouter := router.PathPrefix("/oauth2").Subrouter()
	guardOpenIDRoutes(userRouter, serverRouter)
	var reached error
	serverRouter.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_, reached = provider.NewAccessRequest(context.Background(), r, &openid.DefaultSession{})
		w.WriteHeader(http.StatusBadRequest)
	})

	post := func(assertion string) string {
		reached = nil
		form := url.Values{
			"grant_type":            {"client_credentials"},
			"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
			"client_assertion":      {assertion},
		}
		req := httptest.NewRequest("POST", "https://cosmos.example.com/oauth2/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		router.ServeHTTP(httptest.NewRecorder(), req)
		if reached == nil {
			return "accepted"
		}
		e := fosite.ErrorToRFC6749Error(reached)
		return e.ErrorField + " | " + e.HintField + " | " + e.DebugField
	}

	// an ordinary request is read whole: fosite gets as far as the assertion's claims
	if answer := post(nestedAssertion(3)); !strings.Contains(answer, "'sub'") {
		t.Errorf("an ordinary assertion: fosite answered %q, want the complaint about its missing 'sub' claim", answer)
	}
	// the hostile one never reaches the decoder (without the limit this test process
	// ends here): net/http stops reading at the limit, and for a urlencoded body
	// ParseMultipartForm drops that error, so fosite sees an empty form
	if answer := post(nestedAssertion(3_700_000)); !strings.HasPrefix(answer, "invalid_request") || strings.Contains(answer, "'sub'") {
		t.Errorf("a 9.4 MB nested assertion: fosite answered %q, want invalid_request before its claims are read", answer)
	}
	if limit := int64(maxOAuthBody); limit > 1<<20 {
		t.Errorf("the OpenID body limit is %d bytes; above 1 MiB the nesting it lets through starts to matter", limit)
	}
}

// The limit is hooked on the server's own OpenID routers.
func TestOpenIDBodyLimitIsHooked(t *testing.T) {
	source, err := os.ReadFile("httpServer.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(source), "guardOpenIDRoutes(userRouter, serverRouter)"); n != 1 {
		t.Errorf("httpServer.go guards the /oauth2 routers %d times, want exactly once (fork_api_inputs.go)", n)
	}
}

// keyInHeader is a JWT whose header carries an RSA key of 2×bits bits, the
// shape of GO-2026-6810: go-jose v3 validates the key while it reads the header.
// The numbers need not be primes: the cost is spent before that is found out.
func keyInHeader(t *testing.T, bits int) (header map[string]any, token string) {
	t.Helper()
	b := func(x *big.Int) string { return base64.RawURLEncoding.EncodeToString(x.Bytes()) }
	odd := func() *big.Int {
		x, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), uint(bits)))
		if err != nil {
			t.Fatal(err)
		}
		return x.SetBit(x, bits-1, 1).SetBit(x, 0, 1)
	}
	p, q := odd(), odd()
	n := new(big.Int).Mul(p, q)
	header = map[string]any{"alg": "RS256", "jwk": map[string]string{"kty": "RSA", "n": b(n), "e": "AQAB", "d": b(new(big.Int).Sub(n, big.NewInt(3))), "p": b(p), "q": b(q)}}
	raw, _ := json.Marshal(header)
	return header, base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"x"}`)) + ".c2ln"
}

// The OpenID routes, composed like the server's, refuse a JWT that carries a
// large key in its header, in the form and in the address, compact or in JSON
// form, before fosite reads it; without the guard each of these costs about 45
// seconds of processor (go-jose v3, GO-2026-6810). An ordinary header just
// under the limit still reaches fosite.
func TestOpenIDRoutesRefuseAKeyInTheHeader(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := compose.ComposeAllEnabled(&fosite.Config{GlobalSecret: []byte("0123456789abcdef0123456789abcdef")}, storage.NewMemoryStore(), key)

	router := mux.NewRouter()
	userRouter := router.PathPrefix("/oauth2").Subrouter()
	serverRouter := router.PathPrefix("/oauth2").Subrouter()
	guardOpenIDRoutes(userRouter, serverRouter)
	reached := false
	serverRouter.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		reached = true
		provider.NewAccessRequest(context.Background(), r, &openid.DefaultSession{})
		w.WriteHeader(http.StatusBadRequest)
	})
	userRouter.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		reached = true
		provider.NewAuthorizeRequest(context.Background(), r)
		w.WriteHeader(http.StatusBadRequest)
	})
	send := func(req *http.Request) (bool, *httptest.ResponseRecorder) {
		reached = false
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return reached, rec
	}
	post := func(field, value string) (bool, *httptest.ResponseRecorder) {
		form := url.Values{"grant_type": {"client_credentials"}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, field: {value}}
		req := httptest.NewRequest("POST", "https://cosmos.example.com/oauth2/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return send(req)
	}

	header, forged := keyInHeader(t, 16384)
	if len(forged) >= maxOAuthBody-1024 {
		t.Fatalf("the forged JWT is %d bytes, it must fit within the body limit to test the header limit", len(forged))
	}
	jsonForm, _ := json.Marshal(map[string]any{"protected": base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`)), "header": header,
		"payload": base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"x"}`)), "signature": "c2ln"})
	refused := map[string]func() (bool, *httptest.ResponseRecorder){
		"client_assertion in the form":  func() (bool, *httptest.ResponseRecorder) { return post("client_assertion", forged) },
		"assertion in the form":         func() (bool, *httptest.ResponseRecorder) { return post("assertion", forged) },
		"client_assertion in JSON form": func() (bool, *httptest.ResponseRecorder) { return post("client_assertion", " \n"+string(jsonForm)) },
		"request in the address": func() (bool, *httptest.ResponseRecorder) {
			return send(httptest.NewRequest("GET", "https://cosmos.example.com/oauth2/auth?request="+forged, nil))
		},
		"id_token_hint in the address, with spaces": func() (bool, *httptest.ResponseRecorder) {
			return send(httptest.NewRequest("GET", "https://cosmos.example.com/oauth2/auth?id_token_hint="+url.QueryEscape(forged[:10]+" \t"+forged[10:]), nil))
		},
	}
	for name, try := range refused {
		got, rec := try()
		if got || rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"error":"invalid_request"`) {
			t.Errorf("%s: reached fosite %v, answered %d %q; want refused before fosite with invalid_request", name, got, rec.Code, rec.Body.String())
		}
	}

	// a header just under the limit (a long key id, no key) is passed on
	pad := strings.Repeat("k", maxJOSEHeader*3/4-64)
	ordinary := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"`+pad+`"}`)) + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"x":1}`)) + ".c2ln"
	if len(strings.SplitN(ordinary, ".", 2)[0]) > maxJOSEHeader {
		t.Fatal("the ordinary header is over the limit, fix the test")
	}
	if got, rec := post("client_assertion", ordinary); !got {
		t.Errorf("an ordinary client_assertion was refused: %d %q", rec.Code, rec.Body.String())
	}
	if got, rec := send(httptest.NewRequest("GET", "https://cosmos.example.com/oauth2/auth?client_id=x&state=a.b.c", nil)); !got {
		t.Errorf("an ordinary authorization request was refused: %d %q", rec.Code, rec.Body.String())
	}
}
