package withdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
)

// openLoginForms opens the login form of each realm the folder's files import, once, through Keycloak's built-in
// account-console client. A realm whose file declares key providers without an HMAC and an AES one gets those keys
// from Keycloak on their first use, created without a lock: parallel first sign-ins then lose all logins but one (a
// redirect back to the form, logged as expired_code). After one opened form the keys exist.
func openLoginForms(ctx context.Context, address, authority, folder string) error {
	names, err := realmNames(folder)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(authority)) {
		return errors.New("the server authority is not PEM")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	defer client.CloseIdleConnections()
	// The client requires PKCE; the form is only opened, so nobody keeps the verifier.
	challenge := sha256.Sum256([]byte(rand.Text()))
	for _, name := range names {
		issuer := address + "/realms/" + url.PathEscape(name)
		query := url.Values{
			"response_type": {"code"}, "client_id": {"account-console"}, "redirect_uri": {issuer + "/account/"},
			"scope": {"openid"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
			"code_challenge_method": {"S256"},
		}
		if err := openForm(ctx, client, issuer+"/protocol/openid-connect/auth?"+query.Encode()); err != nil {
			return fmt.Errorf("opening the login form of realm %q: %w", name, err)
		}
	}
	return nil
}

func openForm(ctx context.Context, client *http.Client, authorization string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, authorization, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	_, err = io.Copy(io.Discard, response.Body) // read to its end, so the next poll reuses the connection
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("answered %s, want the form", response.Status)
	}
	return err
}

// realmNames are the realms of the folder's JSON files, which Keycloak imports at start.
func realmNames(folder string) ([]string, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	files, err := fs.Glob(root.FS(), "*.json")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, file := range files {
		raw, err := root.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var realm struct {
			Name string `json:"realm"`
		}
		if err := json.Unmarshal(raw, &realm); err != nil {
			return nil, fmt.Errorf("reading the realm file %s: %w", file, err)
		}
		names = append(names, realm.Name)
	}
	return names, nil
}
