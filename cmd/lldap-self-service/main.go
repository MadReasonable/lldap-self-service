// Command lldap-self-service serves a form where people create their own LLDAP
// account. A signup creates the user with no password, gives them the groups
// and attributes the config names, and then runs the password step, which
// gives them a way to set one: usually an email, from LLDAP or Authelia,
// with a link to set it. Cleanup, if configured, deletes signups that an
// admin never approved. Custom commands can run before and after each
// signup and each deletion.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/lldap"
	"github.com/MadReasonable/lldap-self-service/internal/serve"
	"github.com/MadReasonable/lldap-self-service/internal/setup"
)

const usage = `usage: lldap-self-service <command> [-config FILE]

Commands:
  serve        serve the signup form, and run cleanup if it is configured
  setup-lldap  create the groups and user attributes the config needs in LLDAP
  check        check the config, LLDAP, the password step and the commands, and exit
  show-config  print the config as the service uses it, defaults included, and exit
  health       exit 0 if the service answers /health at its listen address
  version      print the version
`

const defaultConfigPath = "/etc/lldap-self-service/config.yaml"

// version is set at build time by the release workflow and the Dockerfile:
// -ldflags "-X main.version=v0.1.0".
var version = ""

// currentVersion is the version set at build time, else the module version
// Go records from the build's tag or commit, else "dev".
func currentVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd := os.Args[1]
	if cmd == "version" {
		fmt.Println(currentVersion())
		return
	}
	flags := flag.NewFlagSet(cmd, flag.ExitOnError)
	configPath := flags.String("config", defaultConfigPath, "the config file")
	flags.Parse(os.Args[2:])

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd {
	case "serve", "setup-lldap", "check":
		err = run(ctx, cmd, *configPath, log)
	case "show-config":
		err = showConfig(*configPath, os.Stdout)
	case "health":
		err = health(ctx, *configPath)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		log.Error(cmd, "err", err)
		os.Exit(1)
	}
}

// showConfig prints the config as the service uses it. It reads only the
// config file, not the password file or LLDAP, so it works wherever the
// file can be read, and whether or not LLDAP answers.
func showConfig(configPath string, w io.Writer) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("config '%s': %w", configPath, err)
	}
	return cfg.Show(w)
}

func run(ctx context.Context, cmd, configPath string, log *slog.Logger) error {
	if cmd == "setup-lldap" {
		// setup-lldap needs LLDAP only, not the certificate, which may not
		// be readable by whoever runs it.
		cfg, err := config.Load(configPath)
		if err != nil {
			return fmt.Errorf("config '%s': %w", configPath, err)
		}
		secret, err := os.ReadFile(cfg.LLDAP.PasswordFile)
		if err != nil {
			return fmt.Errorf("lldap.password_file: %w", err)
		}
		dir := lldap.New(cfg.LLDAP.URL, cfg.LLDAP.Username, strings.TrimSpace(string(secret)), &http.Client{Timeout: 30 * time.Second})
		return setup.Prepare(ctx, cfg, dir, func(what string) { log.Info("setup-lldap", "created", what) })
	}

	in, err := serve.Build(configPath, log)
	if err != nil {
		return err
	}
	dir, step := in.Clients()
	if cmd == "check" {
		if err := serve.Check(ctx, in.Config(), dir, step); err != nil {
			return err
		}
		log.Info("check", "outcome", "ok")
		return nil
	}

	// serve refuses only what the config itself gets wrong, above. Whether
	// LLDAP and Authelia answer and match the config can change while it
	// runs, so a problem there is a warning: signups fail until it is
	// fixed, and each cleanup run checks again before deleting anything.
	if err := serve.Check(ctx, in.Config(), dir, step); err != nil {
		log.Warn("serve", "outcome", "starting anyway; signups fail until this is fixed", "err", err)
	}
	return serve.New(configPath, in, log).Run(ctx, currentVersion())
}
