package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

func runHealthcheck(args []string) error {
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	endpoint := flags.String("url", "http://127.0.0.1:8080/healthz", "HTTP(S) health endpoint")
	timeout := flags.Duration("timeout", 2*time.Second, "health request deadline")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *timeout <= 0 {
		return errors.New("healthcheck requires no positional arguments and a positive timeout")
	}
	target, err := url.Parse(*endpoint)
	if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") || target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return errors.New("healthcheck URL must be HTTP(S) without credentials, query, or fragment")
	}
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Timeout:       *timeout,
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Get(target.String()) // #nosec G107 -- URL is operator-supplied CLI input, not an incoming HTTP request; redirects and proxies are disabled.
	if err != nil {
		return errors.New("healthcheck request failed")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck returned HTTP %d", response.StatusCode)
	}
	return nil
}
