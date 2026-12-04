package livetest

// Live tests run the service's code against a real LLDAP and Authelia, so
// that what the unit tests' fakes assume is checked against the real thing.
// They are skipped unless a target is given:
//
//	-live.docker       a throwaway LLDAP, Authelia and Mailpit, from
//	                   test-env/compose.yaml, started and removed by the
//	                   tests; Mailpit catches Authelia's mail, so a test can
//	                   follow the reset link and sign in
//	-live.config=FILE  the LLDAP and Authelia a service config names, such as
//	                   a deployment's; the config's password step, which may
//	                   send mail, runs only with -live.email
//
// Everything the tests create is named with -live.prefix, and they delete
// it when they end, along with anything an earlier run left; cleanup is
// shown only prefixed users, so a real pending signup is never deleted. The
// tests change LLDAP's attribute schema only on the throwaway target.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/authelia"
	"github.com/MadReasonable/lldap-self-service/internal/cleanup"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/lldap"
	"github.com/MadReasonable/lldap-self-service/internal/password"
	"github.com/MadReasonable/lldap-self-service/internal/setup"
	"github.com/MadReasonable/lldap-self-service/internal/signup"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

var (
	liveDocker = flag.Bool("live.docker", false, "run the live tests against a throwaway LLDAP, Authelia and Mailpit in Docker")
	liveConfig = flag.String("live.config", "", "run the live tests against the LLDAP and Authelia this service config names")
	livePrefix = flag.String("live.prefix", "test-self-service-", "what every test user and group starts with; must end in '-'")
	liveEmail  = flag.String("live.email", "", "an email pattern with {id} in it, such as {id}@example.com; set, one signup also runs the config's password step, which may send an email")
)

// liveTarget is one LLDAP the live tests run against.
type liveTarget struct {
	name    string
	cfg     *config.Config
	lldap   *lldap.Client
	step    password.Step // the real password step, or nil to use a fake
	scratch bool          // the tests may change its attribute schema
	// LLDAP's LDAP ports, for password.method form, each of which its tests
	// run against; none skips them.
	ldapURLs []string

	// Only the throwaway stack has these: a client that trusts its
	// Authelia's certificate, and Mailpit's address, to read the mail.
	web  *http.Client
	mail string
}

var (
	liveTargets []liveTarget
	liveRun     string // in every name this run creates, so runs never collide
)

func TestMain(m *testing.M) {
	flag.Parse()
	code, err := runLive(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "live tests:", err)
		code = 1
	}
	os.Exit(code)
}

func runLive(m *testing.M) (int, error) {
	if !*liveDocker && *liveConfig == "" {
		return m.Run(), nil
	}
	if !strings.HasSuffix(*livePrefix, "-") || !signup.UsernamePattern.MatchString(strings.ToLower(*livePrefix)+"x") {
		return 0, fmt.Errorf("-live.prefix '%s' must be a valid start of a username and end in '-'", *livePrefix)
	}
	if *liveEmail != "" && !strings.Contains(*liveEmail, "{id}") {
		return 0, fmt.Errorf("-live.email '%s' has no {id}, so every test user would get the same address", *liveEmail)
	}
	liveRun = randomHex(3)
	client := &http.Client{Timeout: 30 * time.Second}
	ctx := context.Background()

	if *liveDocker {
		target, stop, err := startStack(ctx)
		if err != nil {
			return 0, err
		}
		defer stop()
		liveTargets = append(liveTargets, target)
	}
	if *liveConfig != "" {
		cfg, err := config.Load(*liveConfig)
		if err != nil {
			return 0, fmt.Errorf("-live.config: %w", err)
		}
		secret, err := os.ReadFile(cfg.LLDAP.PasswordFile)
		if err != nil {
			return 0, fmt.Errorf("-live.config: lldap.password_file: %w", err)
		}
		target := liveTarget{
			name:     "config",
			cfg:      cfg,
			lldap:    lldap.New(cfg.LLDAP.URL, cfg.LLDAP.Username, strings.TrimSpace(string(secret)), client),
			ldapURLs: nonEmpty(cfg.LLDAP.LDAPURL),
		}
		// The form method sends no email; TestLiveFormPassword runs it.
		if *liveEmail != "" && cfg.Password.Method != config.MethodForm {
			target.step = password.New(cfg, target.lldap, authelia.New(cfg.Authelia.URL, client))
		}
		liveTargets = append(liveTargets, target)
	}
	for _, target := range liveTargets {
		if err := sweep(ctx, target.lldap, strings.ToLower(*livePrefix)); err != nil {
			return 0, fmt.Errorf("%s: removing what earlier runs left: %w", target.name, err)
		}
		if err := setup.Check(ctx, target.cfg, target.lldap); err != nil {
			return 0, fmt.Errorf("%s: LLDAP does not match the config, so the tests cannot run: %w", target.name, err)
		}
	}
	return m.Run(), nil
}

// autheliaHost is the name the throwaway Authelia's certificate is for, and
// the name in its authelia_url; Authelia requires an https address.
const autheliaHost = "auth.example.test"

// startStack starts test-env/compose.yaml as a project of its own,
// waits for LLDAP to accept a sign-in and Authelia to answer, and prepares
// LLDAP with setup-lldap's own code. The function it returns removes the stack.
func startStack(ctx context.Context) (liveTarget, func(), error) {
	project := "lldap-self-service-live-" + randomHex(4)
	dir, err := os.MkdirTemp("", project)
	if err != nil {
		return liveTarget{}, nil, err
	}
	adminPassword := randomHex(16)
	certPEM, err := writeCertificate(dir, autheliaHost)
	if err != nil {
		os.RemoveAll(dir)
		return liveTarget{}, nil, err
	}
	// The service checks an ldaps:// certificate against the system's
	// roots, as it does in a deployment, so the tests add this run's
	// certificate to them. On Linux, Go reads SSL_CERT_DIR in place of
	// its default folders, and still reads its default bundle file; it
	// reads them once, at the first check, which comes after this.
	trust := filepath.Join(dir, "trust")
	if err := os.Mkdir(trust, 0o755); err != nil {
		os.RemoveAll(dir)
		return liveTarget{}, nil, err
	}
	if err := os.WriteFile(filepath.Join(trust, "live.pem"), certPEM, 0o644); err != nil {
		os.RemoveAll(dir)
		return liveTarget{}, nil, err
	}
	os.Setenv("SSL_CERT_DIR", trust)

	// go test runs in the package's folder, two below the repository's.
	compose := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "docker", append([]string{"compose", "-p", project, "-f", "../../test-env/compose.yaml"}, args...)...)
		cmd.Env = append(os.Environ(), "LIVE_ADMIN_PASSWORD="+adminPassword, "LIVE_CERTS="+dir)
		return cmd.CombinedOutput()
	}
	stop := func() {
		compose("down", "-v")
		os.RemoveAll(dir)
	}
	fail := func(err error) (liveTarget, func(), error) {
		if logs, lerr := compose("logs", "--no-color", "--tail", "20"); lerr == nil {
			err = fmt.Errorf("%w\n%s", err, logs)
		}
		stop()
		return liveTarget{}, nil, err
	}
	// --wait returns once every service is healthy, so the ports read
	// below belong to containers that will not be restarted.
	if out, err := compose("up", "-d", "--quiet-pull", "--wait", "--wait-timeout", "120"); err != nil {
		return fail(fmt.Errorf("starting the stack: %v: %s", err, strings.TrimSpace(string(out))))
	}
	port := func(service, inside string) (string, error) {
		out, err := compose("port", service, inside)
		if err != nil {
			return "", fmt.Errorf("finding %s's port: %v: %s", service, err, out)
		}
		return strings.TrimSpace(string(out)), nil
	}
	lldapAddr, err := port("lldap", "17170")
	if err != nil {
		return fail(err)
	}
	autheliaAddr, err := port("authelia", "9091")
	if err != nil {
		return fail(err)
	}
	mailAddr, err := port("mailpit", "8025")
	if err != nil {
		return fail(err)
	}
	ldapAddr, err := port("lldap", "3890")
	if err != nil {
		return fail(err)
	}
	ldapsAddr, err := port("lldap", "6360")
	if err != nil {
		return fail(err)
	}
	// The service calls Authelia at https://auth.example.test, exactly its
	// authelia_url: Authelia refuses a reset requested at any other address,
	// a port included. web trusts only this run's certificate, and connects
	// that name to the port Docker chose, so the stack needs no DNS name.
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	web := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots},
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if host, _, _ := net.SplitHostPort(addr); host == autheliaHost {
					addr = autheliaAddr
				}
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
		},
	}

	pwFile := filepath.Join(dir, "password")
	cfgFile := filepath.Join(dir, "config.yaml")
	os.WriteFile(pwFile, []byte(adminPassword), 0o600)
	// The stack's config names a signup time attribute, which setup-lldap
	// creates below, so the tests cover recording the time and cleanup.
	os.WriteFile(cfgFile, []byte(fmt.Sprintf(
		"lldap:\n  url: http://%s\n  username: admin\n  password_file: %s\npassword:\n  method: authelia\nauthelia:\n  url: https://%s\nsignup:\n  time_attribute: signup-time\n",
		lldapAddr, pwFile, autheliaHost)), 0o600)
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return fail(err)
	}
	dirClient := lldap.New(cfg.LLDAP.URL, "admin", adminPassword, web)
	auth := authelia.New(cfg.Authelia.URL, web)

	deadline := time.Now().Add(90 * time.Second)
	for {
		_, err = dirClient.Groups(ctx)
		if err == nil {
			err = auth.Healthy(ctx)
		}
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return fail(fmt.Errorf("the stack was not ready within 90 seconds: %w", err))
	}
	if err := setup.Prepare(ctx, cfg, dirClient, func(string) {}); err != nil {
		return fail(fmt.Errorf("setup-lldap: %w", err))
	}
	return liveTarget{
		name: "docker", cfg: cfg, lldap: dirClient, step: password.New(cfg, dirClient, auth), scratch: true,
		ldapURLs: []string{"ldap://" + ldapAddr, "ldaps://" + ldapsAddr}, web: web, mail: "http://" + mailAddr,
	}, stop, nil
}

// writeCertificate writes a self-signed certificate for host and its key
// to dir, as cert.pem and key.pem, readable by Authelia's user in its
// container, and returns the certificate. It is also for 127.0.0.1, where
// the tests reach LLDAP's LDAPS port.
func writeCertificate(dir, host string) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := os.Chmod(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), certPEM, 0o644); err != nil {
		return nil, err
	}
	// The key is a throwaway for a name that cannot resolve and the
	// loopback address, and Authelia and LLDAP run as other users in their
	// containers, so it is readable by all.
	return certPEM, os.WriteFile(filepath.Join(dir, "key.pem"), keyPEM, 0o644)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// eachTarget runs f as a subtest for each live target, or skips.
func eachTarget(t *testing.T, f func(t *testing.T, tg liveTarget)) {
	t.Helper()
	if len(liveTargets) == 0 {
		t.Skip("no live target; set -live.docker or -live.config")
	}
	for _, tg := range liveTargets {
		t.Run(tg.name, func(t *testing.T) { f(t, tg) })
	}
}

// liveName is a name for something this run creates, starting with the
// prefix, lower-cased as LLDAP stores user IDs.
func liveName(tag string) string {
	return strings.ToLower(*livePrefix + liveRun + "-" + tag)
}

func liveAddress(id string) string {
	if *liveEmail == "" {
		return id + "@example.invalid" // RFC 2606: never delivered
	}
	return strings.ReplaceAll(*liveEmail, "{id}", id)
}

// with is the target's config with edit applied, completed again so the
// pending rule and defaults follow the edit.
func (tg liveTarget) with(t *testing.T, edit func(*config.Config)) *config.Config {
	t.Helper()
	c := *tg.cfg
	c.Signup.Groups = append([]string(nil), tg.cfg.Signup.Groups...)
	c.Signup.Attributes = map[string]string{}
	for k, v := range tg.cfg.Signup.Attributes {
		c.Signup.Attributes[k] = v
	}
	c.Limits = config.LimitsConfig{Window: config.Duration(time.Hour), PerAddress: 1000, Total: 1000}
	// The tests post forms without a password, which the form method's
	// form requires; TestLiveFormPassword sets the method itself.
	if c.Password.Method == config.MethodForm {
		c.Password = config.PasswordConfig{Method: config.MethodNone}
		c.LLDAP.LDAPURL = ""
	}
	edit(&c)
	if err := c.Complete(); err != nil {
		t.Fatalf("test config: %v", err)
	}
	return &c
}

// liveForm is the signup form for cfg, as serve builds it.
func liveForm(t *testing.T, cfg *config.Config, dir signup.Directory, step password.Step) http.Handler {
	t.Helper()
	s, err := signup.New(cfg, dir, step, liveLog(t))
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func liveLog(t *testing.T) *slog.Logger {
	if testing.Verbose() {
		return slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// sweep deletes every user and group whose name starts with prefix: what
// this run made, or what an earlier one left.
func sweep(ctx context.Context, c *lldap.Client, prefix string) error {
	users, err := c.Users(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if strings.HasPrefix(u.ID, prefix) {
			if err := c.DeleteUser(ctx, u.ID); err != nil {
				return err
			}
		}
	}
	groups, err := c.Groups(ctx)
	if err != nil {
		return err
	}
	for key, id := range groups {
		if strings.HasPrefix(key, prefix) {
			if err := c.DeleteGroup(ctx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// liveGroup creates a group for one test and deletes it when the test ends.
func liveGroup(t *testing.T, tg liveTarget, name string) {
	t.Helper()
	ctx := context.Background()
	if err := tg.lldap.CreateGroup(ctx, name); err != nil {
		t.Fatalf("creating group '%s': %v", name, err)
	}
	t.Cleanup(func() {
		groups, err := tg.lldap.Groups(ctx)
		if id, ok := groups.ID(name); err == nil && ok {
			tg.lldap.DeleteGroup(ctx, id)
		}
	})
}

// forget deletes a user when the test ends, if it still exists.
func forget(t *testing.T, tg liveTarget, id string) {
	t.Cleanup(func() {
		ctx := context.Background()
		if exists, err := tg.lldap.UserExists(ctx, id); err == nil && exists {
			tg.lldap.DeleteUser(ctx, id)
		}
	})
}

func liveUser(t *testing.T, tg liveTarget, id string) directory.User {
	t.Helper()
	u, err := tg.lldap.User(context.Background(), id)
	if err != nil {
		t.Fatalf("reading user '%s': %v", id, err)
	}
	return u
}

// TestLiveSignup signs a user up through the real handler and reads back
// what LLDAP stored, then has the same username and the same address in
// other capitals refused.
func TestLiveSignup(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		ctx := context.Background()
		group := liveName("grp")
		liveGroup(t, tg, group)
		cfg := tg.with(t, func(c *config.Config) {
			c.Signup.Groups = []string{strings.ToUpper(group)} // LLDAP's group in other capitals
		})

		step := password.Step(&testkit.Step{})
		if tg.step != nil {
			// The real step: on -live.config, the one email a run sends,
			// and only with -live.email; on -live.docker, Authelia's, which
			// Mailpit catches.
			step = tg.step
		}
		h := liveForm(t, cfg, tg.lldap, step)

		id := liveName("su")
		typed := strings.ToUpper(id[:1]) + id[1:] // a capital that the ID drops and the display name keeps
		email := liveAddress(id)
		forget(t, tg, id)
		f := testkit.Values(map[string]string{"user_id": typed, "mail": email, "first_name": "Live", "last_name": "Test"})
		if w := testkit.Post(h, f, nil); w.Code != http.StatusOK {
			t.Fatalf("signup: status %d, body:\n%s", w.Code, w.Body)
		}

		u := liveUser(t, tg, id)
		if u.Email != email || u.DisplayName != typed {
			t.Errorf("email '%s', display name '%s'; want '%s', '%s'", u.Email, u.DisplayName, email, typed)
		}
		for attr, want := range map[string]string{"first_name": "Live", "last_name": "Test"} {
			if got := u.Attributes.Get(attr); len(got) != 1 || got[0] != want {
				t.Errorf("%s = %v, want %s", attr, got, want)
			}
		}
		// The time is recorded only if the target's config names an
		// attribute for it.
		if timeAttr := cfg.Signup.TimeAttribute; timeAttr != "" {
			times := u.Attributes.Get(timeAttr)
			if len(times) != 1 {
				t.Fatalf("%s = %v, want one value", timeAttr, times)
			}
			signedUp, err := time.Parse(time.RFC3339, times[0])
			if err != nil || time.Since(signedUp) > time.Minute || time.Since(signedUp) < -time.Minute {
				t.Errorf("%s = '%s', want the time of the signup in RFC 3339, which cleanup parses: %v", timeAttr, times[0], err)
			}
		}
		if len(u.Groups) != 1 || !directory.SameName(u.Groups[0], group) {
			t.Errorf("groups %v, want the existing '%s'", u.Groups, group)
		}

		taken := testkit.Values(map[string]string{"user_id": id, "mail": liveAddress(liveName("other")), "first_name": "Live"})
		if w := testkit.Post(h, taken, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "username is taken") {
			t.Errorf("same username: status %d, want 409 and the taken message", w.Code)
		}
		other := liveName("other")
		inUse := testkit.Values(map[string]string{"user_id": other, "mail": strings.ToUpper(email), "first_name": "Live"})
		forget(t, tg, other)
		if w := testkit.Post(h, inUse, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "<dialog open") {
			t.Errorf("same address in capitals: status %d, want 409 and the dialog; LLDAP's mail filter may not ignore case", w.Code)
		}
		if exists, _ := tg.lldap.UserExists(ctx, other); exists {
			t.Errorf("'%s' was created though its address was in use", other)
		}
	})
}

// TestLiveSignupUndo has the last step fail and checks LLDAP has no user.
func TestLiveSignupUndo(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		id := liveName("undo")
		forget(t, tg, id)
		h := liveForm(t, tg.with(t, func(*config.Config) {}), tg.lldap, &testkit.Step{Err: fmt.Errorf("refused")})
		f := testkit.Values(map[string]string{"user_id": id, "mail": liveAddress(id), "first_name": "Live"})
		if w := testkit.Post(h, f, nil); w.Code != http.StatusInternalServerError {
			t.Errorf("status %d, want 500", w.Code)
		}
		if exists, err := tg.lldap.UserExists(context.Background(), id); err != nil || exists {
			t.Errorf("'%s' left behind (%v)", id, err)
		}
	})
}

// prefixedView is LLDAP as cleanup sees it in the live tests: only the
// users this run made, so a real signup in the same directory is never
// deleted.
type prefixedView struct {
	*lldap.Client
	prefix string
}

func (v prefixedView) Users(ctx context.Context) ([]directory.User, error) {
	all, err := v.Client.Users(ctx)
	var mine []directory.User
	for _, u := range all {
		if strings.HasPrefix(u.ID, v.prefix) {
			mine = append(mine, u)
		}
	}
	return mine, err
}

// TestLiveCleanup creates signups in each state and runs one cleanup.
func TestLiveCleanup(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		if tg.cfg.Signup.TimeAttribute == "" {
			t.Skip("the config sets no signup.time_attribute, which cleanup requires")
		}
		ctx := context.Background()
		pending := liveName("pend")
		liveGroup(t, tg, pending)
		cfg := tg.with(t, func(c *config.Config) {
			c.Signup.Groups = []string{pending}
			c.Cleanup = config.CleanupConfig{After: config.Age(time.Hour), Pending: &config.PendingConfig{If: []string{"in-group:" + pending}}}
		})
		groups, err := tg.lldap.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		gid, _ := groups.ID(pending)

		old := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
		recent := time.Now().UTC().Format(time.RFC3339)
		signup := func(tag, signedUp string, inPending bool) string {
			id := liveName(tag)
			forget(t, tg, id)
			attrs := map[string]string{}
			if signedUp != "" {
				attrs[cfg.Signup.TimeAttribute] = signedUp
			}
			if err := tg.lldap.CreateUser(ctx, directory.NewUser{ID: id, Email: liveAddress(id), DisplayName: id, Attributes: attrs}); err != nil {
				t.Fatalf("creating '%s': %v", id, err)
			}
			if inPending {
				if err := tg.lldap.AddUserToGroup(ctx, id, gid); err != nil {
					t.Fatalf("adding '%s' to '%s': %v", id, pending, err)
				}
			}
			return id
		}
		due := signup("due", old, true)
		approved := signup("appr", old, false)
		fresh := signup("new", recent, true)
		byHand := signup("hand", "", true)

		view := prefixedView{tg.lldap, strings.ToLower(*livePrefix + liveRun)}
		if err := cleanup.New(cfg, view, tg.lldap, liveLog(t)).Once(ctx); err != nil {
			t.Fatal(err)
		}
		for id, wantKept := range map[string]bool{due: false, approved: true, fresh: true, byHand: true} {
			if exists, err := tg.lldap.UserExists(ctx, id); err != nil || exists != wantKept {
				t.Errorf("'%s' exists = %v, want %v (%v)", id, exists, wantKept, err)
			}
		}
	})
}

// TestLiveCleanupByCreationDate runs cleanup with LLDAP's own creation_date
// as the time attribute: the unit tests' fake only assumes LLDAP's schema
// lists it as a date and time and returns it with each user in a form
// cleanup can parse. It needs nothing in LLDAP's schema, so it runs on any
// target.
func TestLiveCleanupByCreationDate(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		ctx := context.Background()
		pending := liveName("cdate")
		liveGroup(t, tg, pending)
		const after = 3 * time.Second
		cfg := tg.with(t, func(c *config.Config) {
			c.Signup.TimeAttribute = config.CreationDate
			c.Signup.Groups = []string{pending}
			c.Cleanup = config.CleanupConfig{After: config.Age(after), Pending: &config.PendingConfig{If: []string{"in-group:" + pending}}}
		})
		groups, err := tg.lldap.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		gid, _ := groups.ID(pending)
		create := func(tag string) string {
			id := liveName(tag)
			forget(t, tg, id)
			if err := tg.lldap.CreateUser(ctx, directory.NewUser{ID: id, Email: liveAddress(id), DisplayName: id}); err != nil {
				t.Fatalf("creating '%s': %v", id, err)
			}
			if err := tg.lldap.AddUserToGroup(ctx, id, gid); err != nil {
				t.Fatalf("adding '%s' to '%s': %v", id, pending, err)
			}
			return id
		}
		older := create("cold")
		time.Sleep(after + time.Second)
		newer := create("cnew")

		view := prefixedView{tg.lldap, strings.ToLower(*livePrefix + liveRun)}
		if err := cleanup.New(cfg, view, tg.lldap, liveLog(t)).Once(ctx); err != nil {
			t.Fatal(err)
		}
		for id, wantKept := range map[string]bool{older: false, newer: true} {
			if exists, err := tg.lldap.UserExists(ctx, id); err != nil || exists != wantKept {
				t.Errorf("'%s' exists = %v, want %v (%v)", id, exists, wantKept, err)
			}
		}
	})
}

// TestLiveSchema checks what the unit tests' fake assumes about LLDAP's
// schema and groups. It changes the schema, so it runs only on the
// throwaway LLDAP.
func TestLiveSchema(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		if !tg.scratch {
			t.Skip("changes LLDAP's attribute schema; runs only with -live.docker")
		}
		ctx := context.Background()

		if err := tg.lldap.AddUserAttribute(ctx, liveName("bad_name"), "STRING"); err == nil {
			t.Error("LLDAP accepted an attribute name with an underscore; directory.AttributeNamePattern is stricter than it needs to be")
		}

		timeAttr := liveName("time")
		cfg := tg.with(t, func(c *config.Config) { c.Signup.TimeAttribute = timeAttr })
		var created []string
		if err := setup.Prepare(ctx, cfg, tg.lldap, func(s string) { created = append(created, s) }); err != nil {
			t.Fatalf("setup-lldap: %v", err)
		}
		if len(created) != 1 {
			t.Errorf("setup-lldap created %v, want the time attribute only", created)
		}
		if a, ok := mustAttrs(t, tg).Get(strings.ToUpper(timeAttr)); !ok || a.Type != "DATE_TIME" {
			t.Errorf("'%s' = %+v, %v; want a date and time, found in any case", timeAttr, a, ok)
		}
		created = nil
		if err := setup.Prepare(ctx, cfg, tg.lldap, func(s string) { created = append(created, s) }); err != nil || len(created) != 0 {
			t.Errorf("second setup-lldap created %v (%v), want nothing", created, err)
		}

		wrong := liveName("text")
		if err := tg.lldap.AddUserAttribute(ctx, wrong, "STRING"); err != nil {
			t.Fatal(err)
		}
		if err := setup.Check(ctx, tg.with(t, func(c *config.Config) { c.Signup.TimeAttribute = wrong }), tg.lldap); err == nil || !strings.Contains(err.Error(), "is STRING") {
			t.Errorf("check with a text time attribute: %v, want 'is STRING'", err)
		}

		group := liveName("case")
		liveGroup(t, tg, group)
		if err := tg.lldap.CreateGroup(ctx, strings.ToUpper(group)); err == nil {
			t.Error("LLDAP created a group differing only in case; the fake refuses that")
		}
		created = nil
		if err := setup.Prepare(ctx, tg.with(t, func(c *config.Config) { c.Signup.Groups = []string{strings.ToUpper(group)} }), tg.lldap,
			func(s string) { created = append(created, s) }); err != nil || len(created) != 0 {
			t.Errorf("setup-lldap with the group in other capitals created %v (%v), want nothing", created, err)
		}
	})
}

// TestLiveFormFields signs up through a form with a custom field and a
// photo, and reads back what LLDAP stored: the unit tests' fake only assumes
// LLDAP takes a custom text attribute and a base64 JPEG this way. It creates
// an attribute, so it runs only on the throwaway LLDAP.
func TestLiveFormFields(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		if !tg.scratch {
			t.Skip("changes LLDAP's attribute schema; runs only with -live.docker")
		}
		ctx := context.Background()
		attr := liveName("nick")
		cfg := tg.with(t, func(c *config.Config) {
			c.Signup.Form = []config.FieldConfig{{Field: config.FieldMail}, {Field: config.FieldUserID}, {Field: attr}, {Field: config.FieldAvatar}}
		})
		if err := setup.Prepare(ctx, cfg, tg.lldap, func(string) {}); err != nil {
			t.Fatalf("setup-lldap: %v", err)
		}
		h := liveForm(t, cfg, tg.lldap, &testkit.Step{})

		id := liveName("form")
		forget(t, tg, id)
		fields := map[string]string{"user_id": id, "mail": liveAddress(id), attr: "Sunny"}
		if w := testkit.MultipartPost(h, fields, testkit.JPEG(t, testkit.Photo(1600, 1200))); w.Code != http.StatusOK {
			t.Fatalf("signup: status %d, body:\n%s", w.Code, w.Body)
		}

		u := liveUser(t, tg, id)
		if got := u.Attributes.Get(attr); len(got) != 1 || got[0] != "Sunny" {
			t.Errorf("%s = %v, want Sunny", attr, got)
		}
		if got := u.Attributes.Get("first_name"); len(got) != 0 && got[0] != "" {
			t.Errorf("first_name = %v on a form without the field, want it unset", got)
		}
		photo := u.Attributes.Get("avatar")
		if len(photo) != 1 {
			t.Fatalf("avatar = %d values, want 1", len(photo))
		}
		raw, err := base64.StdEncoding.DecodeString(photo[0])
		if err != nil {
			t.Fatalf("LLDAP returned an avatar that is not base64: %v", err)
		}
		if b := testkit.Decoded(t, raw).Bounds(); b.Dx() != 512 || b.Dy() != 384 {
			t.Errorf("stored avatar is %dx%d, want 512x384", b.Dx(), b.Dy())
		}
	})
}

// TestLiveAuthelia follows a signup to the end, as a person would: the
// email Authelia sends, its reset link, choosing a password, and signing in
// with it. It needs Mailpit to read the email, so it runs only on the
// throwaway stack.
func TestLiveAuthelia(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		if tg.mail == "" {
			t.Skip("reads the email from Mailpit; runs only with -live.docker")
		}
		id := liveName("auth")
		email := liveAddress(id)
		forget(t, tg, id)
		h := liveForm(t, tg.with(t, func(*config.Config) {}), tg.lldap, tg.step)
		f := testkit.Values(map[string]string{"user_id": id, "mail": email, "first_name": "Live"})
		if w := testkit.Post(h, f, nil); w.Code != http.StatusOK {
			t.Fatalf("signup: status %d, body:\n%s", w.Code, w.Body)
		}

		token := resetToken(t, tg, email)

		jar, _ := cookiejar.New(nil)
		web := *tg.web
		web.Jar = jar
		api := func(path string, body map[string]any) {
			t.Helper()
			b, _ := json.Marshal(body)
			resp, err := web.Post(tg.cfg.Authelia.URL+path, "application/json", bytes.NewReader(b))
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			// Authelia 4.39 answers every failure with "status":"KO", but
			// a password set without error with an empty body (from source).
			if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), `"KO"`) {
				t.Fatalf("%s: status %d: %s", path, resp.StatusCode, raw)
			}
		}
		chosen := "Live-" + randomHex(12)
		api("/api/reset-password/identity/finish", map[string]any{"token": token})
		api("/api/reset-password", map[string]any{"password": chosen})
		web.Jar, _ = cookiejar.New(nil) // a fresh browser, signed in by nothing but the password
		api("/api/firstfactor", map[string]any{"username": id, "password": chosen, "keepMeLoggedIn": false})

		resp, err := web.Get(tg.cfg.Authelia.URL + "/api/state")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var state struct {
			Data struct {
				Username            string `json:"username"`
				AuthenticationLevel int    `json:"authentication_level"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&state); err != nil || state.Data.Username != id || state.Data.AuthenticationLevel < 1 {
			t.Errorf("after signing in, Authelia's state is %+v (%v); want '%s' signed in", state.Data, err, id)
		}
	})
}

// TestLiveAutheliaUsernameCase signs up with capitals in the username, which
// the pages show back as typed while LLDAP stores it lower-cased, and then
// uses the name as typed where a person would: signing in to Authelia, and
// asking Authelia for a reset. The pages can show the typed name only
// because both work. It needs Mailpit, so it runs only on the throwaway
// stack.
func TestLiveAutheliaUsernameCase(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		if tg.mail == "" {
			t.Skip("reads the email from Mailpit; runs only with -live.docker")
		}
		id := liveName("case")
		typed := strings.ToUpper(id[:1]) + id[1:len(id)-4] + strings.ToUpper(id[len(id)-4:])
		if typed == id {
			t.Fatalf("the test's username '%s' has no letters to capitalize", id)
		}
		email := liveAddress(id)
		forget(t, tg, id)
		h := liveForm(t, tg.with(t, func(*config.Config) {}), tg.lldap, tg.step)
		f := testkit.Values(map[string]string{"user_id": typed, "mail": email, "first_name": "Live"})
		w := testkit.Post(h, f, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("signup: status %d, body:\n%s", w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), "<strong>"+typed+"</strong>") {
			t.Errorf("the confirmation page does not show the username as typed, '%s':\n%s", typed, w.Body)
		}
		if u := liveUser(t, tg, id); u.ID != id {
			t.Errorf("LLDAP stores the user as '%s', want '%s'", u.ID, id)
		}

		jar, _ := cookiejar.New(nil)
		web := *tg.web
		web.Jar = jar
		api := func(path string, body map[string]any) {
			t.Helper()
			b, _ := json.Marshal(body)
			resp, err := web.Post(tg.cfg.Authelia.URL+path, "application/json", bytes.NewReader(b))
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), `"KO"`) {
				t.Fatalf("%s: status %d: %s", path, resp.StatusCode, raw)
			}
		}
		chosen := "Live-" + randomHex(12)
		api("/api/reset-password/identity/finish", map[string]any{"token": resetToken(t, tg, email)})
		api("/api/reset-password", map[string]any{"password": chosen})

		// Signing in with the name as typed.
		web.Jar, _ = cookiejar.New(nil)
		api("/api/firstfactor", map[string]any{"username": typed, "password": chosen, "keepMeLoggedIn": false})
		resp, err := web.Get(tg.cfg.Authelia.URL + "/api/state")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var state struct {
			Data struct {
				Username            string `json:"username"`
				AuthenticationLevel int    `json:"authentication_level"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&state); err != nil || !strings.EqualFold(state.Data.Username, id) || state.Data.AuthenticationLevel < 1 {
			t.Fatalf("after signing in as '%s', Authelia's state is %+v (%v); want '%s' signed in", typed, state.Data, err, id)
		}
		t.Logf("signed in as '%s'; Authelia's session has the username '%s'", typed, state.Data.Username)

		// Asking for a reset with the name as typed. Authelia answers the
		// same whether or not it knows the name, so the email is the proof.
		before := mailCount(t, tg, email)
		web.Jar, _ = cookiejar.New(nil)
		api("/api/reset-password/identity/start", map[string]any{"username": typed})
		deadline := time.Now().Add(30 * time.Second)
		for mailCount(t, tg, email) == before {
			if time.Now().After(deadline) {
				t.Fatalf("no reset email to '%s' within 30 seconds of asking as '%s'", email, typed)
			}
			time.Sleep(time.Second)
		}
	})
}

// mailCount is how many emails Mailpit holds for address.
func mailCount(t *testing.T, tg liveTarget, address string) int {
	t.Helper()
	var found struct {
		Messages []struct {
			ID string `json:"ID"`
		} `json:"messages"`
	}
	if err := getJSON(tg.mail+"/api/v1/search?query="+queryEscape("to:"+address), &found); err != nil {
		t.Fatalf("asking Mailpit for the emails to '%s': %v", address, err)
	}
	return len(found.Messages)
}

// TestLiveLLDAPReset signs up with password.method lldap and follows
// LLDAP's email as far as its reset link: the unit tests' fake only assumes
// LLDAP's endpoint, read from source. Choosing the password goes on in
// LLDAP's web page, through OPAQUE, which the tests do not drive. It needs
// Mailpit to read the email, so it runs only on the throwaway stack.
func TestLiveLLDAPReset(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		if tg.mail == "" {
			t.Skip("reads the email from Mailpit; runs only with -live.docker")
		}
		cfg := tg.with(t, func(c *config.Config) {
			c.Password = config.PasswordConfig{Method: config.MethodLLDAP}
			c.Authelia.URL = ""
			c.LoginURL = ""
		})
		step := password.New(cfg, tg.lldap, nil)
		if err := step.Healthy(context.Background()); err != nil {
			t.Fatalf("check: %v", err)
		}

		id := liveName("lreset")
		email := liveAddress(id)
		forget(t, tg, id)
		h := liveForm(t, cfg, tg.lldap, step)
		f := testkit.Values(map[string]string{"user_id": id, "mail": email, "first_name": "Live"})
		if w := testkit.Post(h, f, nil); w.Code != http.StatusOK {
			t.Fatalf("signup: status %d, body:\n%s", w.Code, w.Body)
		}

		token := mailedToken(t, tg, email, `http://lldap\.example\.test/reset-password/step2/([A-Za-z0-9]+)`)
		resp, err := http.Get(tg.cfg.LLDAP.URL + "/auth/reset/step2/" + token)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			UserID string `json:"userId"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out.UserID != id {
			t.Errorf("LLDAP's reset link: status %d, user '%s' (%v); want 200 and '%s'", resp.StatusCode, out.UserID, err, id)
		}
	})
}

// formConfig is the target's config with password.method form, setting
// passwords at ldapURL.
func formConfig(t *testing.T, tg liveTarget, ldapURL string) *config.Config {
	t.Helper()
	return tg.with(t, func(c *config.Config) {
		c.Password = config.PasswordConfig{Method: config.MethodForm}
		c.LLDAP.LDAPURL = ldapURL
		c.Authelia.URL = ""
		c.LoginURL = ""
	})
}

// formPost is a signup for id with password typed in both boxes.
func formPost(id, password string) map[string]string {
	return map[string]string{
		"user_id": id, "mail": liveAddress(id), "first_name": "Live",
		"password": password, "password_repeat": password,
	}
}

// eachLDAPURL runs f for each of the target's LDAP ports, and skips if it
// has none. tag is "form" for ldap:// and "forms" for ldaps://, short
// enough for a username with liveName.
func eachLDAPURL(t *testing.T, tg liveTarget, f func(t *testing.T, ldapURL, tag string)) {
	t.Helper()
	if len(tg.ldapURLs) == 0 {
		t.Skip("needs LLDAP's LDAP port: runs with -live.docker, or a -live.config with lldap.ldap_url")
	}
	for _, u := range tg.ldapURLs {
		scheme, _, _ := strings.Cut(u, ":")
		tag := "form"
		if scheme == "ldaps" {
			tag = "forms"
		}
		t.Run(scheme, func(t *testing.T) { f(t, u, tag) })
	}
}

// TestLiveFormPassword signs a user up with password.method form, over
// LDAP and LDAPS, then signs in to LLDAP with the password typed on the
// form, and is refused with it trimmed.
func TestLiveFormPassword(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		eachLDAPURL(t, tg, func(t *testing.T, ldapURL, tag string) {
			cfg := formConfig(t, tg, ldapURL)
			step := password.New(cfg, tg.lldap, nil)
			if err := step.Healthy(context.Background()); err != nil {
				t.Fatalf("check: %v", err)
			}

			id := liveName(tag)
			forget(t, tg, id)
			const chosen = " a password with spaces "
			h := liveForm(t, cfg, tg.lldap, step)
			if w := testkit.Post(h, testkit.Values(formPost(id, chosen)), nil); w.Code != http.StatusOK {
				t.Fatalf("signup: status %d, body:\n%s", w.Code, w.Body)
			}

			signIn := func(password string) int {
				t.Helper()
				body, _ := json.Marshal(map[string]string{"username": id, "password": password})
				resp, err := http.Post(cfg.LLDAP.URL+"/auth/simple/login", "application/json", bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				return resp.StatusCode
			}
			if code := signIn(chosen); code != http.StatusOK {
				t.Errorf("signing in with the password from the form: status %d, want 200", code)
			}
			if code := signIn(strings.TrimSpace(chosen)); code == http.StatusOK {
				t.Error("signing in with the password trimmed succeeded; the spaces typed were lost")
			}
		})
	})
}

// TestLiveFormPasswordFailure has the password step fail, at an address
// with no LDAP port, with the wrong admin password, and over LDAPS at a
// name the certificate is not for, and checks that
// check reports it and the signup leaves no user behind.
func TestLiveFormPasswordFailure(t *testing.T) {
	eachTarget(t, func(t *testing.T, tg liveTarget) {
		eachLDAPURL(t, tg, func(t *testing.T, ldapURL, tag string) {
			scheme, _, _ := strings.Cut(ldapURL, ":")
			nothing := freeAddress(t)
			type liveFailure struct{ name, tag, ldapURL, adminPassword, want string }
			cases := []liveFailure{
				{"no port", tag + "x", scheme + "://" + nothing, "", "connecting to LLDAP's LDAP port"},
				{"wrong password", tag + "y", ldapURL, "not-the-admin-password", "signing in to LLDAP's LDAP port"},
			}
			if scheme == "ldaps" {
				// The certificate is for 127.0.0.1, not localhost, so this
				// fails only if the service checks the certificate.
				cases = append(cases, liveFailure{"wrong name", tag + "z", strings.Replace(ldapURL, "127.0.0.1", "localhost", 1), "", "certificate is valid for"})
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					cfg := formConfig(t, tg, tc.ldapURL)
					admin := tg.lldap
					if tc.adminPassword != "" {
						// The LDAP port gets the wrong password; the GraphQL
						// API, which creates and deletes the user, the right one.
						admin = lldap.New(cfg.LLDAP.URL, cfg.LLDAP.Username, tc.adminPassword, &http.Client{Timeout: 30 * time.Second})
					}
					step := password.New(cfg, admin, nil)
					if err := step.Healthy(context.Background()); err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Errorf("check: %v, want an error containing '%s'", err, tc.want)
					}

					id := liveName(tc.tag)
					forget(t, tg, id)
					h := liveForm(t, cfg, tg.lldap, step)
					if w := testkit.Post(h, testkit.Values(formPost(id, "long enough")), nil); w.Code != http.StatusInternalServerError {
						t.Errorf("signup: status %d, want 500", w.Code)
					}
					if exists, err := tg.lldap.UserExists(context.Background(), id); err != nil || exists {
						t.Errorf("user '%s' exists %v (%v); want it deleted again", id, exists, err)
					}
				})
			}
		})
	})
}

// freeAddress is a loopback address and port nothing listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func nonEmpty(s ...string) []string {
	var out []string
	for _, v := range s {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// resetToken waits for the email Authelia sends to address, and returns the
// token from its reset link.
func resetToken(t *testing.T, tg liveTarget, address string) string {
	t.Helper()
	return mailedToken(t, tg, address, `/reset-password/step2\?token=([A-Za-z0-9._-]+)`)
}

// mailedToken waits for an email to address, and returns what the first
// group of pattern matches in it.
func mailedToken(t *testing.T, tg liveTarget, address, pattern string) string {
	t.Helper()
	link := regexp.MustCompile(pattern)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var found struct {
			Messages []struct {
				ID string `json:"ID"`
			} `json:"messages"`
		}
		if getJSON(tg.mail+"/api/v1/search?query="+queryEscape("to:"+address), &found) == nil && len(found.Messages) > 0 {
			var msg struct {
				Text string `json:"Text"`
				HTML string `json:"HTML"`
			}
			if err := getJSON(tg.mail+"/api/v1/message/"+found.Messages[0].ID, &msg); err != nil {
				t.Fatalf("reading the email: %v", err)
			}
			if m := link.FindStringSubmatch(msg.Text + msg.HTML); m != nil {
				return m[1]
			}
			t.Fatalf("the email to '%s' has no reset link:\n%s", address, msg.Text)
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("no email to '%s' within 30 seconds", address)
	return ""
}

func getJSON(u string, out any) error {
	resp, err := http.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func queryEscape(s string) string { return neturl.QueryEscape(s) }

func mustAttrs(t *testing.T, tg liveTarget) directory.AttributeSchemas {
	t.Helper()
	a, err := tg.lldap.UserAttributes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// formOf builds a form from fields.
