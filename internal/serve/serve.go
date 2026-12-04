// Package serve runs the serve command: it builds an instance of the
// service from the config files (the LLDAP client, the password step, the
// form and cleanup), serves it on the config's addresses, plain HTTP and
// HTTPS, and on SIGHUP builds a new instance from the files and swaps it
// in, all or nothing.
//
// A reload changes everything but the addresses, which are bound once:
// a changed listen or tls.listen is logged and waits for a restart. It reads
// the LLDAP password and the certificate again, so a renewed certificate
// reaches new connections without a restart. Requests in flight finish on
// the instance that took them.
package serve

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/authelia"
	"github.com/MadReasonable/lldap-self-service/internal/cleanup"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/listen"
	"github.com/MadReasonable/lldap-self-service/internal/lldap"
	"github.com/MadReasonable/lldap-self-service/internal/password"
	"github.com/MadReasonable/lldap-self-service/internal/setup"
	"github.com/MadReasonable/lldap-self-service/internal/signup"
)

// Instance is the service as one config builds it.
type Instance struct {
	cfg    *config.Config
	dir    *lldap.Client
	step   password.Step
	signup *signup.Signup
	form   http.Handler
	cert   *tls.Certificate // nil if the config serves no HTTPS
	stop   context.CancelFunc
}

// Build loads the config at path and builds an instance from it, reading
// the LLDAP password and the certificate. It contacts nothing: whether
// LLDAP and Authelia answer is Check's question.
func Build(path string, log *slog.Logger) (*Instance, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, fmt.Errorf("config '%s': %w", path, err)
	}
	secret, err := os.ReadFile(cfg.LLDAP.PasswordFile)
	if err != nil {
		return nil, fmt.Errorf("lldap.password_file: %w", err)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	dir := lldap.New(cfg.LLDAP.URL, cfg.LLDAP.Username, strings.TrimSpace(string(secret)), client)
	step := password.New(cfg, dir, authelia.New(cfg.Authelia.URL, client))
	in := &Instance{cfg: cfg, dir: dir, step: step, stop: func() {}}
	if cfg.TLS.ServesTLS() {
		cert, err := tls.LoadX509KeyPair(cfg.TLS.Cert, cfg.TLS.Key)
		if err != nil {
			return nil, fmt.Errorf("tls.cert '%s' and tls.key '%s': %w", cfg.TLS.Cert, cfg.TLS.Key, err)
		}
		in.cert = &cert
	}
	if in.signup, err = signup.New(cfg, dir, step, log); err != nil {
		return nil, err
	}
	in.form = in.signup.Handler()
	return in, nil
}

// Clients are the instance's LLDAP client and password step, for the
// setup-lldap and check commands.
func (in *Instance) Clients() (*lldap.Client, password.Step) { return in.dir, in.step }

// Config is the config the instance was built from.
func (in *Instance) Config() *config.Config { return in.cfg }

// start runs the instance's cleanup, if configured, until stop.
func (in *Instance) start(log *slog.Logger) {
	if !in.cfg.Cleanup.After.On() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	in.stop = cancel
	go cleanup.New(in.cfg, in.dir, in.dir, log).Run(ctx)
}

// Check checks LLDAP against the config, what the password step needs,
// and that every command can be run, and reports every problem it finds.
// check fails on them; serve warns.
func Check(ctx context.Context, cfg *config.Config, dir setup.Schema, step password.Step) error {
	errs := []error{setup.Check(ctx, cfg, dir), step.Healthy(ctx)}
	for key, c := range cfg.Commands() {
		if key != "password" { // the step's own check covers it
			errs = append(errs, c.Found(key))
		}
	}
	return errors.Join(errs...)
}

// Service is the running service: the instance serving now, and the
// addresses it was started on.
type Service struct {
	path    string
	log     *slog.Logger
	current atomic.Pointer[Instance]
	// main is listen; https is tls.listen, or "" when HTTPS shares main.
	// Both are fixed when the service starts.
	main, https string
}

// New starts a service from in, which Build made from the config at path,
// the file a reload reads again.
func New(path string, in *Instance, log *slog.Logger) *Service {
	s := &Service{path: path, log: log, main: in.cfg.Listen, https: in.cfg.TLS.Listen}
	s.current.Store(in)
	in.start(log)
	return s
}

// Reload builds an instance from the config files and swaps it in, or logs
// why it cannot and keeps the running one.
func (s *Service) Reload(ctx context.Context) {
	in, err := Build(s.path, s.log)
	if err != nil {
		s.log.Error("reload", "outcome", "failed; the running config stays", "err", err)
		return
	}
	if in.cfg.Listen != s.main || in.cfg.TLS.Listen != s.https {
		s.log.Warn("reload", "outcome", "listen and tls.listen take effect on restart", "listen", s.main, "tls_listen", s.https)
	}
	old := s.current.Load()
	// The limits keep the attempts they have counted, unless they changed.
	in.signup.Continue(old.signup)
	if err := Check(ctx, in.cfg, in.dir, in.step); err != nil {
		s.log.Warn("reload", "outcome", "reloaded anyway; signups fail until this is fixed", "err", err)
	}
	s.current.Store(in)
	old.stop()
	in.start(s.log)
	s.log.Info("reload", "outcome", "reloaded")
}

// httpsAddress is where HTTPS is served, for a redirect to it.
func (s *Service) httpsAddress() string {
	if s.https != "" {
		return s.https
	}
	return s.main
}

// plain serves main's plain HTTP: the form, or with tls.serve https, a
// redirect to HTTPS.
func (s *Service) plain() http.Handler {
	redirect := listen.RedirectToTLS(s.httpsAddress())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in := s.current.Load()
		if in.cfg.TLS.Serve == config.ServeHTTPS {
			redirect.ServeHTTP(w, r)
			return
		}
		in.form.ServeHTTP(w, r)
	})
}

// form serves the running instance's form, over HTTPS.
func (s *Service) form() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.current.Load().form.ServeHTTP(w, r)
	})
}

// errNoHTTPS refuses a handshake on an address the running config serves
// no HTTPS on, as after a reload that turns HTTPS off.
var errNoHTTPS = errors.New("no HTTPS is served on this address")

// tlsConfig takes each handshake's certificate from the instance running
// then, so a reload's certificate reaches new connections. shared is
// whether HTTPS on this address shares it with plain HTTP.
func (s *Service) tlsConfig(shared bool) *tls.Config {
	return &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		in := s.current.Load()
		if in.cert == nil || shared != (s.https == "") {
			return nil, errNoHTTPS
		}
		return in.cert, nil
	}}
}

// Run serves until ctx ends, reloading on each SIGHUP, then gives requests
// in flight up to 10 seconds to finish.
func (s *Service) Run(ctx context.Context, version string) error {
	type site struct {
		addr          string
		plain, secure http.Handler
		tls           *tls.Config
	}
	sites := []site{{s.main, s.plain(), s.form(), s.tlsConfig(true)}}
	if s.https != "" {
		sites = append(sites, site{s.https, listen.RedirectToTLS(s.https), s.form(), s.tlsConfig(false)})
	}

	var listeners []net.Listener
	for _, st := range sites {
		ln, err := net.Listen("tcp", st.addr)
		if err != nil {
			for _, open := range listeners {
				open.Close()
			}
			return err
		}
		listeners = append(listeners, ln)
	}
	errs := make(chan error, 2*len(sites))
	var servers []*http.Server
	for i, st := range sites {
		plain, secure := listen.Split(listeners[i])
		plainServer, tlsServer := newServer(st.plain), newServer(st.secure)
		tlsServer.TLSConfig = st.tls
		servers = append(servers, plainServer, tlsServer)
		go func() { errs <- plainServer.Serve(plain) }()
		go func() { errs <- tlsServer.ServeTLS(secure, "", "") }()
	}

	cfg := s.current.Load().cfg
	attrs := []any{"version", version, "listen", s.main, "tls", cfg.TLS.Serve, "cleanup_after", time.Duration(cfg.Cleanup.After).String()}
	if s.https != "" {
		attrs = append(attrs, "tls_listen", s.https)
	}
	s.log.Info("serve", attrs...)

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	for running := true; running; {
		select {
		case err := <-errs:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
		case <-hup:
			s.Reload(ctx)
		case <-ctx.Done():
			running = false
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, server := range servers {
		server.Shutdown(shutdown)
	}
	s.current.Load().stop()
	return nil
}

func newServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
	}
}
