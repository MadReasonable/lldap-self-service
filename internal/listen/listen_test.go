package listen

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

func answer(text string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, text) })
}

// One address answers plain HTTP and HTTPS, each from its own server.
func TestSplit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	plain, secure := Split(ln)
	plainServer := &http.Server{Handler: answer("plain")}
	tlsServer := &http.Server{Handler: answer("tls")}
	cert, key := testkit.Certificate(t)
	go plainServer.Serve(plain)
	go tlsServer.ServeTLS(secure, cert, key)
	defer plainServer.Close()
	defer tlsServer.Close()

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for scheme, want := range map[string]string{"http": "plain", "https": "tls"} {
		resp, err := client.Get(scheme + "://" + ln.Addr().String() + "/")
		if err != nil {
			t.Fatalf("%s: %v", scheme, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != want {
			t.Errorf("%s: answered by '%s', want '%s'", scheme, body, want)
		}
	}
}

// A plain request is sent to the same host, path and query under https://
// on the HTTPS address's port, with 308, so a POST stays a POST.
func TestRedirectToTLS(t *testing.T) {
	w := httptest.NewRecorder()
	RedirectToTLS("0.0.0.0:8443").ServeHTTP(w, httptest.NewRequest(http.MethodPost, "http://signup.example.com:8080/?x=1", strings.NewReader("")))
	if w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "https://signup.example.com:8443/?x=1" {
		t.Errorf("status %d, location '%s'", w.Code, w.Header().Get("Location"))
	}
}
