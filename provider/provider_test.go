package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ThingsPanel/thingspanel-notification-gotify/sdk"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func request() sdk.SendRequest {
	r := sdk.SendRequest{APIVersion: "1.0", DeliveryID: "d", AttemptID: "a", TenantID: "tenant", InstanceID: "instance", ConfigVersion: 1, Channel: "webhook", Recipient: sdk.Recipient{Kind: "webhook", Address: "default"}, Content: sdk.Content{Kind: "text", Text: "fixture", Title: "test"}, Config: map[string]any{"app_token": "fixtureonly"}, ExpiresAt: time.Now().Add(time.Minute)}
	if mode == "telegram" {
		r.Channel = "im"
		r.Recipient = sdk.Recipient{Kind: "chat_id", Address: "-123"}
		r.Config = map[string]any{"bot_token": "12345:fixtureonlyfixtureonly", "chat_id": "-123"}
	}
	return r
}
func local(t *testing.T, fn http.HandlerFunc) *Provider {
	t.Helper()
	s := httptest.NewServer(fn)
	t.Cleanup(s.Close)
	return &Provider{origin: s.URL, client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func TestAccept(t *testing.T) {
	p := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("wrong wire method")
		}
		var b map[string]any
		if json.NewDecoder(r.Body).Decode(&b) != nil {
			t.Fatal("wrong JSON")
		}
		if mode == "telegram" {
			if !strings.HasSuffix(r.URL.Path, "/sendMessage") || b["chat_id"] != "-123" || b["text"] != "test\nfixture" {
				t.Errorf("bad telegram request: %v", b)
			}
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":3,"chat":{"id":-123}}}`)
		} else {
			if r.URL.Path != "/message" || r.Header.Get("X-Gotify-Key") != "fixtureonly" || b["message"] != "fixture" {
				t.Error("bad Gotify request")
			}
			fmt.Fprint(w, `{"id":3,"message":"fixture"}`)
		}
	})
	r, e := p.Send(context.Background(), request())
	if e != nil || r.Outcome != "accepted" || r.ReceiptExpected || r.ProviderMessageID != "3" {
		t.Fatalf("%+v %v", r, e)
	}
}
func TestValidateAndBadTargetNoNetwork(t *testing.T) {
	p := local(t, func(http.ResponseWriter, *http.Request) { t.Error("validation called network") })
	r := request()
	v := p.Validate(context.Background(), sdk.ValidateRequest{Config: r.Config})
	if !v.Valid {
		t.Fatal(v)
	}
	r.Recipient.Address = "not allowed"
	out, _ := p.Send(context.Background(), r)
	if out.Outcome != "rejected" {
		t.Fatal(out)
	}
	r = request()
	r.ExpiresAt = time.Now().Add(-time.Second)
	out, _ = p.Send(context.Background(), r)
	if out.Outcome != "rejected" {
		t.Fatal(out)
	}
}
func TestUnknown(t *testing.T) {
	for _, body := range []string{"not json", strings.Repeat("X", 65537), `{"ok":true,"result":{"message_id":99,"chat":{"id":9}}}`} {
		p := local(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		out, _ := p.Send(context.Background(), request())
		if out.Outcome != "unknown" || out.Error.Retryable {
			t.Fatal(out)
		}
	}
}
func TestRedirect(t *testing.T) {
	p := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			t.Error("redirect followed")
		}
		http.Redirect(w, r, "/other", 307)
	})
	out, _ := p.Send(context.Background(), request())
	if out.Outcome != "unknown" {
		t.Fatal(out)
	}
}
func TestRefusal(t *testing.T) {
	p := local(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"private-data"}`)
	})
	out, _ := p.Send(context.Background(), request())
	want := "unknown"
	if mode == "telegram" {
		want = "rejected"
	}
	if out.Outcome != want || out.Error.Retryable || strings.Contains(out.Error.Message, "private-data") {
		t.Fatal(out)
	}
}

type failDoer struct{}

func (failDoer) Do(r *http.Request) (*http.Response, error) {
	io.ReadAll(r.Body)
	return nil, errors.New("secret fixture")
}
func TestDisconnectAfterWrite(t *testing.T) {
	p := &Provider{origin: "https://example.test", client: failDoer{}}
	out, _ := p.Send(context.Background(), request())
	if out.Outcome != "unknown" || out.Error.Retryable || strings.Contains(out.Error.Message, "secret") {
		t.Fatal(out)
	}
}

func TestManagedProxyNoDirectFallback(t *testing.T) {
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "CONNECT" || r.Host != "gotify.example.test:443" {
			t.Errorf("unexpected proxy request %s %s", r.Method, r.Host)
		}
		if r.Header.Get("Proxy-Authorization") == "" {
			t.Error("missing proxy auth")
		}
		if r.Header.Get("X-Gotify-Key") != "" {
			t.Error("provider token leaked to proxy")
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	p, e := NewManaged(strings.Replace(proxy.URL, "http://", "http://plugin:fixture@", 1))
	if e != nil {
		t.Fatal(e)
	}
	r := request()
	r.Config["origin"] = "https://gotify.example.test"
	if !p.Validate(context.Background(), sdk.ValidateRequest{Config: r.Config}).Valid {
		t.Fatal("valid managed config rejected")
	}
	out, _ := p.Send(context.Background(), r)
	if out.Outcome != "unknown" || calls.Load() != 1 {
		t.Fatalf("unexpected proxy outcome: %+v calls=%d", out, calls.Load())
	}
	for _, origin := range []string{"https://127.0.0.1", "https://gotify.example.test:8443", "https://x.example.test/path", "https://user@x.example.test", "https://x.example.test?", "http://x.example.test"} {
		r.Config["origin"] = origin
		out, _ = p.Send(context.Background(), r)
		if out.Outcome != "rejected" || calls.Load() != 1 {
			t.Fatalf("unsafe origin accepted: %s", origin)
		}
	}
	delete(r.Config, "origin")
	out, _ = p.Send(context.Background(), r)
	if out.Outcome != "rejected" || calls.Load() != 1 {
		t.Fatal("missing origin accepted")
	}
}
func TestOperatorOriginCannotChange(t *testing.T) {
	p, e := New("https://gotify.example.test", "")
	if e != nil {
		t.Fatal(e)
	}
	r := request()
	r.Config["origin"] = "https://other.example.test"
	out, _ := p.Send(context.Background(), r)
	if out.Outcome != "rejected" {
		t.Fatal(out)
	}
	if _, e = NewManaged(""); e == nil {
		t.Fatal("missing proxy accepted")
	}
}

func TestManagedProxySuccessTLS(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/message" || r.Header.Get("X-Gotify-Key") != "fixtureonly" {
			t.Error("wrong upstream request")
		}
		fmt.Fprint(w, `{"id":3,"message":"fixture"}`)
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "example.com:443" || r.Header.Get("Proxy-Authorization") == "" {
			t.Error("wrong CONNECT request")
			w.WriteHeader(403)
			return
		}
		up, e := net.Dial("tcp", target.Listener.Addr().String())
		if e != nil {
			t.Error(e)
			w.WriteHeader(502)
			return
		}
		down, b, e := w.(http.Hijacker).Hijack()
		if e != nil {
			t.Error(e)
			up.Close()
			return
		}
		defer down.Close()
		defer up.Close()
		fmt.Fprint(b, "HTTP/1.1 200 Connection Established\r\n\r\n")
		b.Flush()
		go func() { io.Copy(up, b); up.Close() }()
		io.Copy(down, up)
	}))
	defer proxy.Close()
	p, e := NewManaged(strings.Replace(proxy.URL, "http://", "http://plugin:fixture@", 1))
	if e != nil {
		t.Fatal(e)
	}
	// Only the isolated test's TLS CA is injected; production uses the default trust store.
	p.client.(*http.Client).Transport.(*http.Transport).TLSClientConfig = target.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	p.client.(*http.Client).Transport.(*http.Transport).TLSClientConfig.ServerName = "example.com"
	r := request()
	r.Config["origin"] = "https://example.com"
	out, e := p.Send(context.Background(), r)
	if e != nil || out.Outcome != "accepted" {
		t.Fatalf("TLS fixture result %+v %v", out, e)
	}
}
