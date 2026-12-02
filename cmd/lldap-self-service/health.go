package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/config"
)

// health checks that the service answers /health at the address the
// config's listen names, for the image's HEALTHCHECK, which has no shell
// or curl to do it. It reads only the config file, and contacts no LLDAP
// or Authelia: it says the service is up, not that signups work. Where the
// service serves HTTPS only, it checks over HTTPS, on tls.listen if that is
// set.
func health(ctx context.Context, configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("config '%s': %w", configPath, err)
	}
	https := cfg.TLS.Serve == config.ServeHTTPS
	addr := cfg.Listen
	if https {
		addr = cfg.HTTPSAddress()
	}
	url, err := healthURL(addr, https)
	if err != nil {
		return err
	}
	return checkHealth(ctx, url)
}

// healthURL is the /health address of a service listening at listen. An
// unspecified host, which listens on every address, is reached through the
// loopback address of the same family.
func healthURL(listen string, https bool) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("listen '%s': %w", listen, err)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	scheme := "http://"
	if https {
		scheme = "https://"
	}
	return scheme + net.JoinHostPort(host, port) + "/health", nil
}

// healthClient doesn't check an HTTPS certificate: health reaches the
// service by a loopback address, which a certificate for the service's name
// doesn't cover, and it sends nothing secret.
var healthClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

func checkHealth(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := healthClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return nil
}
