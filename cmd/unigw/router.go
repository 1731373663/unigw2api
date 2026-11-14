package main

import (
	"net"
	"net/http"

	codeartserver "unigw2api/codearts/server"
)

func loopbackURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "http://127.0.0.1:7863"
	}
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	} else if host == "::" {
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func unifiedRouter(gateway, console http.Handler, codeArts *codeartserver.Handler) http.Handler {
	root := http.NewServeMux()
	root.Handle("/v1/", gateway)
	root.Handle("/status", gateway)
	root.Handle("/healthz", gateway)
	if codeArts != nil {
		root.Handle("/codearts-api/", http.StripPrefix("/codearts-api", codeArts))
		root.Handle("/oauth/callback", codeArts)
	} else {
		root.Handle("/codearts-api/", http.NotFoundHandler())
		root.Handle("/oauth/callback", http.NotFoundHandler())
	}
	if console != nil {
		root.Handle("/", console)
	} else {
		root.Handle("/", gateway)
	}
	return root
}
