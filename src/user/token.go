package user

import (
	"net"
	"net/http"
	"github.com/azukaar/cosmos-server/src/utils"
	// Fork addition: v3 is unmaintained (GO-2025-3553 has no fix there); v4 is
	// its drop-in successor with the fix.
	jwt "github.com/golang-jwt/jwt/v4"
	"errors"
	"strconv"
	"strings"
	"time"
	"encoding/json"
)

func shouldCookieBeSecured(req *http.Request) bool {
	config := utils.GetMainConfig()
	ip := req.RemoteAddr

	// the hostname asked for decides: one of an HTTP-only zone never sees a secure cookie again
	if !utils.HostServedOverHTTPS(req.Host) {
		return false
	} else {
		if config.HTTPConfig.AllowHTTPLocalIPAccess && utils.IsLocalIP(ip) {
			return false
		} else {
			return true
		}
	}
}

func quickLoggout(w http.ResponseWriter, req *http.Request, err error) (utils.User, error) {
	utils.Error("UserToken: Token likely falsified", err)
	logOutUser(w, req)
	redirectToReLogin(w, req)
	return utils.User{}, errors.New("Token likely falsified")
}

// tokenValidForHost: a tunneled hop arrives with Host rewritten to the primary
// domain, but the cookie was issued on the peer's TunneledHost alias
func tokenValidForHost(req *http.Request, reqHostNoPort, forDomain string) bool {
	// Fork addition: the host itself or a name under it, see fork_session.go (upstream: any host ending with it)
	if hostWithinDomain(reqHostNoPort, forDomain) {
		return true
	}
	if req.Header.Get("x-cstln-auth") == "" {
		return false
	}
	for _, r := range utils.GetMainConfig().HTTPConfig.ProxyConfig.Routes {
		if h := strings.Split(r.TunneledHost, ":")[0]; h != "" && strings.HasSuffix(h, forDomain) {
			return true
		}
	}
	return false
}

func RefreshUserToken(w http.ResponseWriter, req *http.Request) ([]utils.Permission, bool, utils.User, error) {
	config := utils.GetMainConfig()
	
	// if new install
	if config.NewInstall {
		// check route
		if req.URL.Path != "/cosmos/api/status" && req.URL.Path != "/cosmos/api/newInstall" && req.URL.Path != "/cosmos/api/dns" && req.URL.Path != "/cosmos/api/setup" && req.URL.Path != "/cosmos/api/setup-join" &&
			req.URL.Path != "/cosmos/api/fork/server-profile" { // Fork addition: the wizard reads the server profile, behind the setup code (fork_server_profile.go)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "NEW_INSTALL",
			})
			return nil, false, utils.User{}, errors.New("New install")
		} else {
			return nil, false, utils.User{}, nil
		}
	}

	cookie, err := req.Cookie("jwttoken")

	if err != nil {
		return nil, false, utils.User{}, nil
	}

	tokenString := cookie.Value

	if tokenString == "" {
		return nil, false, utils.User{}, nil
	}

	ed25519Key, errK := jwt.ParseEdPublicKeyFromPEM([]byte(utils.GetPublicAuthKey()))

	if errK != nil {
		utils.Error("UserToken: Cannot read auth public key", errK)
		utils.HTTPError(w, "Authorization Error", http.StatusInternalServerError, "A001")
		return nil, false, utils.User{}, errors.New("Cannot read auth public key")
	}

	parts := strings.Split(tokenString, ".")

	// Fork addition: a cookie without the three parts of a token is refused like any invalid one, see fork_session.go
	if !tokenPartsOK(parts) {
		_, e := quickLoggout(w, req, errors.New("malformed token"))
		return nil, false, utils.User{}, e
	}

	errT := jwt.SigningMethodEdDSA.Verify(strings.Join(parts[0:2], "."), parts[2], ed25519Key)

	if errT != nil {
		if _, e := quickLoggout(w, req, errT); e != nil {
			return nil, false, utils.User{}, errT
		}
	}

	type claimsType struct {
		nickname string
	}

	claims := jwt.MapClaims{}

	_, errP := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
    return ed25519Key, nil
	})

	if errP != nil {
		utils.Error("UserToken: token is not valid", nil)
		logOutUser(w, req)
		redirectToReLogin(w, req)
		return nil, false, utils.User{}, errors.New("Token not valid")
	}

	var (
		nickname      string
		passwordCycle int
		mfaDone       bool
		ok            bool
		forDomain     string
	)

	if nickname, ok = claims["nickname"].(string); !ok {
		if _, e := quickLoggout(w, req, nil); e != nil {
			return nil, false, utils.User{}, e
		}
	}

	if passwordCycleFloat, ok := claims["passwordCycle"].(float64); ok {
		passwordCycle = int(passwordCycleFloat)
	} else {
		if _, e := quickLoggout(w, req, nil); e != nil {
			return nil, false, utils.User{}, e
		}
	}

	if mfaDone, ok = claims["mfaDone"].(bool); !ok {
		if _, e := quickLoggout(w, req, nil); e != nil {
			return nil, false, utils.User{}, e
		}
	}

	if forDomain, ok = claims["forDomain"].(string); !ok {
		if _, e := quickLoggout(w, req, nil); e != nil {
			return nil, false, utils.User{}, e
		}
	}

	reqHostname := req.Host
	reqHostNoPort := strings.Split(reqHostname, ":")[0]

	if !tokenValidForHost(req, reqHostNoPort, forDomain) {
		utils.Error("UserToken: token is not valid for this domain", nil)
		logOutUser(w, req)
		redirectToReLogin(w, req)
		return nil, false, utils.User{}, errors.New("JWT Token not valid for this domain")
	}

	userInBase, errDB := utils.GetUser(nickname)

	if errDB != nil {
		utils.Error("UserToken: User not found", errDB)
		logOutUser(w, req)
		redirectToReLogin(w, req)
		return nil, false, utils.User{}, errors.New("User not found")
	}

	if userInBase.PasswordCycle != passwordCycle {
		utils.Error("UserToken: Password cycle changed, token is too old", nil)
		logOutUser(w, req)
		redirectToReLogin(w, req)
		return nil, false, utils.User{}, errors.New("Password cycle changed, token is too old")
	}

	// Fork addition: a session has a start and a maximum age, see fork_session_life.go
	life, errLife := sessionLifeOf(claims, userInBase)
	if errLife != nil {
		utils.Error("UserToken: "+errLife.Error(), nil)
		logOutUser(w, req)
		redirectToReLogin(w, req)
		return nil, false, utils.User{}, errLife
	}

	requestURL := req.URL.Path
	// Fork addition: no path is exempt from the second factor, see fork_session.go (upstream: three path prefixes)
	isSettingMFA := secondFactorExempt(requestURL)

	userInBase.MFAState = 0

	if !isSettingMFA && (userInBase.MFAKey != "" && userInBase.Was2FAVerified && !mfaDone) {
		utils.Warn("UserToken: MFA required")
		userInBase.MFAState = 1
	} else if !isSettingMFA && (config.RequireMFA && !mfaDone) {
		utils.Warn("UserToken: MFA not set")
		userInBase.MFAState = 2
	}

	// Resolve permissions from the user's current role in DB (not from the JWT)
	// so that role/permission changes take effect immediately.
	permissions := utils.GetRolePermissions(userInBase.Role)
	if permissions == nil {
		utils.Warn("UserToken: No permissions found for role, forcing re-login")
		logOutUser(w, req)
		redirectToReLogin(w, req)
		return nil, false, utils.User{}, errors.New("No permissions for user role")
	}

	// Determine sudo state from sudo-until timestamp
	// Fork addition: the confirmation ends two hours after the password and no
	// request renews it, see fork_session_life.go (upstream re-issued the
	// token with two new hours whenever it was used in its second hour)
	hasSudoPerms := utils.PermissionsHaveSudo(permissions)
	isSudoed := hasSudoPerms && life.sudoActive()
	resendToken := false

	// if close to expiration, refresh
	if int64(claims["iat"].(float64)) + (24 * 3600) < time.Now().Unix() {
		resendToken = true
	}

	// Check if permissions changed since last token — if so, refresh token & cookie
	rawPerms, hasPerms := claims["permissions"].([]interface{})
	permissionsChanged := !hasPerms
	if !permissionsChanged {
		tokenPerms := map[utils.Permission]bool{}
		for _, rp := range rawPerms {
			tokenPerms[utils.Permission(int(rp.(float64)))] = true
		}
		for _, p := range permissions {
			if !tokenPerms[p] {
				permissionsChanged = true
				break
			}
			delete(tokenPerms, p)
		}
		if len(tokenPerms) > 0 {
			permissionsChanged = true
		}
	}
	if permissionsChanged {
		resendToken = true
	}

	if resendToken {
		// Fork addition: the re-issued token continues the session it replaces, see fork_session_life.go
		SendUserToken(w, carriedSession(req, life), userInBase, mfaDone, isSudoed)
	}

	return permissions, isSudoed, userInBase, nil
}


func logOutUser(w http.ResponseWriter, req *http.Request) {
	reqHostname := req.Host
	reqHostNoPort := strings.Split(reqHostname, ":")[0]

	cookie := http.Cookie{
		Name: "jwttoken",
		Value: "",
		Expires: time.Now().Add(-time.Hour * 24 * 365),
		Path: "/",
		Secure: shouldCookieBeSecured(req),
		HttpOnly: true,
	}

	clientCookie := http.Cookie{
		Name: "client-infos",
		Value: "{}",
		Expires: time.Now().Add(-time.Hour * 24 * 365),
		Path: "/",
		Secure: shouldCookieBeSecured(req),
		HttpOnly: false,
	}

	if reqHostNoPort == "localhost" || reqHostNoPort == "0.0.0.0" || net.ParseIP(reqHostNoPort) != nil {
		// Must match the host-only scope used when the cookie was set (see SendUserToken).
		cookie.Domain = ""
		clientCookie.Domain = ""
	} else {
		cookie.Domain = "." + reqHostNoPort
		clientCookie.Domain = "." + reqHostNoPort
	}

	sameSiteLax(&cookie, &clientCookie) // Fork addition: see fork_session.go
	http.SetCookie(w, &cookie)
	http.SetCookie(w, &clientCookie)

	// TODO: logout every other device if asked by increasing passwordcycle
}

func redirectToReLogin(w http.ResponseWriter, req *http.Request) {
	http.Redirect(w, req, "/cosmos-ui/login?invalid=1&redirect=" + req.URL.Path + "&" + req.URL.RawQuery, http.StatusTemporaryRedirect)
}

func redirectToLoginMFA(w http.ResponseWriter, req *http.Request) {
	http.Redirect(w, req, "/cosmos-ui/loginmfa?invalid=1&redirect=" + req.URL.Path + "&" + req.URL.RawQuery, http.StatusTemporaryRedirect)
}

func redirectToNewMFA(w http.ResponseWriter, req *http.Request) {
	http.Redirect(w, req, "/cosmos-ui/newmfa?invalid=1&redirect=" + req.URL.Path + "&" + req.URL.RawQuery, http.StatusTemporaryRedirect)
}

func SendUserToken(w http.ResponseWriter, req *http.Request, user utils.User, mfaDone bool, sudoed bool) {
	reqHostname := req.Host
	reqHostNoPort := strings.Split(reqHostname, ":")[0]

	// Fork addition: when the session started and until when the password
	// counts as confirmed are fixed points that a re-issue copies, see
	// fork_session_life.go (upstream: 14 days and two hours from every issue)
	life := sessionLifeFor(req, user, sudoed)
	expiration := life.cookieExpiry()

	// Resolve permissions from role at token creation time
	perms := utils.GetRolePermissions(user.Role)
	permInts := make([]interface{}, len(perms))
	for i, p := range perms {
		permInts[i] = int(p)
	}

	token := jwt.New(jwt.SigningMethodEdDSA)
	claims := token.Claims.(jwt.MapClaims)
	claims["exp"] = expiration.Unix()
	claims["permissions"] = permInts
	claims["nickname"] = user.Nickname
	claims["passwordCycle"] = user.PasswordCycle
	claims["iat"] = time.Now().Unix()
	claims["nbf"] = time.Now().Unix()
	claims["mfaDone"] = mfaDone
	claims["forDomain"] = reqHostNoPort
	claims[sessionStartClaim] = life.start // Fork addition

	sudoUntil := int64(-1)

	// if sudoed, add a timeout
	if life.sudoUntil > 0 { // Fork addition: the end the session already has (upstream: if sudoed, two hours from now)
		sudoUntil = life.sudoUntil
		claims["sudo-until"] = sudoUntil
	}

	key, err5 := jwt.ParseEdPrivateKeyFromPEM([]byte(utils.GetPrivateAuthKey()))
	
	if err5 != nil {
		utils.Error("UserLogin: Error while retrieving signing key", err5)
		utils.HTTPError(w, "User Logging Error", http.StatusInternalServerError, "UL001")
		return
	}

	tokenString, err4 := token.SignedString(key)

	if err4 != nil {
		utils.Error("UserLogin: Error while signing token", err4)
		utils.HTTPError(w, "User Logging Error", http.StatusInternalServerError, "UL001")
		return
	}

	cookie := http.Cookie{
		Name: "jwttoken",
		Value: tokenString,
		Expires: expiration,
		Path: "/",
		Secure: shouldCookieBeSecured(req),
		HttpOnly: true,
	}

	// Build permissions string for client cookie (reuse perms from above)
	permStrs := make([]string, len(perms))
	for i, p := range perms {
		permStrs[i] = strconv.Itoa(int(p))
	}
	permsString := strings.Join(permStrs, "-")

	clientCookie := http.Cookie{
		Name: "client-infos",
		Value: user.Nickname + "," + permsString + "," + strconv.Itoa(int(sudoUntil)),
		Expires: expiration,
		Path: "/",
		Secure: shouldCookieBeSecured(req),
		HttpOnly: false,
	}

	utils.Log("UserLogin: Setting cookie for " + reqHostNoPort)

	if reqHostNoPort == "localhost" || reqHostNoPort == "0.0.0.0" || net.ParseIP(reqHostNoPort) != nil {
		// IP literals (and localhost) cannot carry a Domain attribute per RFC 6265;
		// browsers reject such Set-Cookie headers, so use a host-only cookie.
		cookie.Domain = ""
		clientCookie.Domain = ""
	} else {
		if utils.IsValidHostname(reqHostNoPort) {
			cookie.Domain = "." + reqHostNoPort
			clientCookie.Domain = "." + reqHostNoPort
		} else {
			utils.Error("UserLogin: Invalid hostname", nil)
			utils.HTTPError(w, "User Logging Error", http.StatusInternalServerError, "UL001")
			return
		}
	}

	sameSiteLax(&cookie, &clientCookie) // Fork addition: see fork_session.go
	http.SetCookie(w, &cookie)
	http.SetCookie(w, &clientCookie)
}