package main

import (
	"encoding/json"
	"fmt"
	"github.com/ThingsPanel/thingspanel-notification-gotify/provider"
	"github.com/ThingsPanel/thingspanel-notification-gotify/sdk"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--manifest" {
		b, e := json.MarshalIndent((&provider.Provider{}).Manifest(), "", "  ")
		if e != nil {
			log.Fatal("manifest encoding failed")
		}
		fmt.Println(string(b))
		return
	}
	var p *provider.Provider
	var e error
	if origin := os.Getenv("GOTIFY_APPROVED_ORIGIN"); origin != "" {
		p, e = provider.New(origin, os.Getenv("GOTIFY_APPROVED_CIDRS"))
	} else if os.Getenv("GOTIFY_APPROVED_CIDRS") != "" {
		log.Fatal("private CIDRs require explicit operator origin")
	} else {
		p, e = provider.NewManaged(os.Getenv("HTTPS_PROXY"))
	}
	if e != nil {
		log.Fatal("invalid operator configuration")
	}
	token := os.Getenv("NOTIFICATION_PLUGIN_TOKEN")
	if strings.TrimSpace(token) == "" {
		log.Fatal("plugin token required")
	}
	listen := os.Getenv("NOTIFICATION_PLUGIN_LISTEN")
	if listen == "" {
		listen = "127.0.0.1:5080"
	}
	h, e := sdk.NewHandler(token, p, sdk.HandlerOptions{})
	if e != nil {
		log.Fatal("invalid plugin handler")
	}
	s := &http.Server{Addr: listen, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	if e = s.ListenAndServe(); e != nil && e != http.ErrServerClosed {
		log.Fatal("plugin listener stopped")
	}
}
