//go:build keycloak

package keycloak_test

import (
	"net/url"
	"strconv"
	"sync"
	"testing"

	"github.com/zh0platform/commons/keycloak"
)

// The module's pinned Keycloak starts with a realm file, serves the run's certificate and signs a user in through its
// own form, back to the client's callback: a pin change that breaks the start or the form fails here.
func TestSignInThroughTheRealmsForm(t *testing.T) {
	signIn(t, "test", "state-1")
}

// Parallel sign-ins, each its own browser, as the first requests to a realm no other test uses, whose file declares an
// RSA key provider only: Keycloak creates its HMAC and AES keys on first use, and without the runner's opened login
// form all but one sign-in lost their login (a redirect back to the form without a code).
func TestParallelFirstSignInsToARealm(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 8 {
		// t.Run on goroutines of its own: the sign-ins run at once, whatever -parallel allows.
		wg.Go(func() {
			t.Run(strconv.Itoa(i), func(t *testing.T) { signIn(t, "parallel", "state-"+strconv.Itoa(i)) })
		})
	}
	wg.Wait()
}

// signIn signs the realm file's first user in with its first client, in a browser of its own, and checks the callback.
func signIn(t *testing.T, name, state string) {
	address, authority := keycloak.URL(t)
	realm := keycloak.ReadRealm(t, "../internal/selftest/realms/"+name+".json")
	user := realm.Users[0]
	query := url.Values{
		"client_id": {realm.Clients[0].ID}, "response_type": {"code"}, "scope": {"openid"},
		"redirect_uri": {realm.Clients[0].RedirectURIs[0]}, "state": {state},
	}
	authorization := address + "/realms/" + realm.Name + "/protocol/openid-connect/auth?" + query.Encode()
	callback := keycloak.SignIn(t, keycloak.Browser(t, authority), authorization, user.Name, user.Credentials[0].Value)
	if callback.Host != "app.test" || callback.Query().Get("code") == "" || callback.Query().Get("state") != state {
		t.Errorf("SignIn(%s) = %s, want the callback with a code and the state", user.Name, callback)
	}
}
