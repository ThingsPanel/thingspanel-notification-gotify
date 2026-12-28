package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ThingsPanel/thingspanel-notification-gotify/sdk"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const mode = "gotify"

type Doer interface {
	Do(*http.Request) (*http.Response, error)
}
type Provider struct {
	client  Doer
	origin  string
	managed bool
}

var telegramToken = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`)
var chat = regexp.MustCompile(`^-?[0-9]{1,19}$`)
var appToken = regexp.MustCompile(`^[A-Za-z0-9_-]{8,200}$`)

func parseOrigin(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("invalid approved HTTPS origin")
	}
	return u, nil
}

// NewManaged uses only the administrator-supplied gateway CONNECT proxy.
// The gateway independently enforces the signed catalog egressHosts list and public DNS.
func NewManaged(proxy string) (*Provider, error) {
	u, e := url.Parse(proxy)
	if e != nil || u.Scheme != "http" || u.Hostname() == "" || u.Port() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.User == nil || u.ForceQuery || u.RawPath != "" {
		return nil, errors.New("invalid managed proxy")
	}
	t := &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext}
	return &Provider{managed: true, client: &http.Client{Transport: t, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func managedOrigin(raw string) bool {
	u, e := parseOrigin(raw)
	if e != nil || u.ForceQuery || u.RawPath != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	h := u.Hostname()
	if len(h) > 253 || h != strings.ToLower(h) || !strings.Contains(h, ".") || net.ParseIP(h) != nil {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if len(label) > 63 || !dnsName.MatchString(label) {
			return false
		}
	}
	return true
}

var dnsName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func (p *Provider) configOK(cfg map[string]any) bool {
	if !appToken.MatchString(val(cfg, "app_token")) {
		return false
	}
	if p.managed {
		return len(cfg) == 2 && managedOrigin(val(cfg, "origin"))
	}
	if len(cfg) == 1 {
		return true
	}
	return len(cfg) == 2 && val(cfg, "origin") == p.origin
}
func New(origin, privateCIDRs string) (*Provider, error) {
	if mode == "telegram" {
		origin = "https://api.telegram.org"
		privateCIDRs = ""
	}
	u, e := parseOrigin(origin)
	if e != nil {
		return nil, e
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	var allow []netip.Prefix
	if privateCIDRs != "" {
		for _, s := range strings.Split(privateCIDRs, ",") {
			p, e := netip.ParsePrefix(strings.TrimSpace(s))
			if e != nil || p.Bits() == 0 {
				return nil, errors.New("invalid operator CIDR")
			}
			allow = append(allow, p)
		}
	}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		h, p, e := net.SplitHostPort(address)
		if e != nil || !strings.EqualFold(h, u.Hostname()) || p != port {
			return nil, errors.New("destination not allowed")
		}
		ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", h)
		if e != nil || len(ips) == 0 {
			return nil, errors.New("resolution failed")
		}
		for _, ip := range ips {
			ip = ip.Unmap()
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() || !ip.IsGlobalUnicast() {
				return nil, errors.New("prohibited destination")
			}
			if ip.IsPrivate() || len(allow) > 0 {
				ok := false
				for _, a := range allow {
					if a.Contains(ip) {
						ok = true
					}
				}
				if !ok {
					return nil, errors.New("address outside approved network")
				}
			}
		}
		d := net.Dialer{Timeout: 3 * time.Second}
		return d.DialContext(ctx, "tcp", net.JoinHostPort(ips[0].Unmap().String(), port))
	}}
	return &Provider{client: &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, origin: origin}, nil
}
func (p *Provider) Manifest() sdk.Manifest {
	props := map[string]any{"app_token": map[string]any{"type": "string", "minLength": 8, "maxLength": 200}}
	props["origin"] = map[string]any{"type": "string", "description": "HTTPS origin; required in managed gateway mode and must match signed catalog egressHosts."}
	required := []string{"app_token"}
	secret := []string{"app_token"}
	channel, kind := "webhook", "webhook"
	address := map[string]any{"const": "default"}
	if mode == "telegram" {
		props = map[string]any{"bot_token": map[string]any{"type": "string", "minLength": 22, "maxLength": 122}, "chat_id": map[string]any{"type": "string", "minLength": 1, "maxLength": 20}}
		required = []string{"bot_token", "chat_id"}
		secret = []string{"bot_token"}
		channel, kind = "im", "chat_id"
		address = map[string]any{"type": "string", "minLength": 1, "maxLength": 20}
	}
	return sdk.Manifest{APIVersion: sdk.APIVersion, PluginID: "thingspanel." + mode, Name: "ThingsPanel " + mode, PluginVersion: "1.0.1", Channels: []string{channel}, ContentModes: []string{"text"}, ConfigSchema: map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": props}, RecipientSchema: map[string]any{"type": "object", "additionalProperties": false, "required": []string{"kind", "address"}, "properties": map[string]any{"kind": map[string]any{"const": kind}, "address": address}}, SecretFields: secret, Capabilities: sdk.Capabilities{DeliveryReceipts: false}}
}
func val(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func validConfig(cfg map[string]any) bool {
	if mode == "gotify" {
		return len(cfg) == 1 && appToken.MatchString(val(cfg, "app_token"))
	}
	id := val(cfg, "chat_id")
	n, e := strconv.ParseInt(id, 10, 64)
	return len(cfg) == 2 && telegramToken.MatchString(val(cfg, "bot_token")) && chat.MatchString(id) && e == nil && n != 0 && strconv.FormatInt(n, 10) == id
}
func (p *Provider) Validate(_ context.Context, r sdk.ValidateRequest) sdk.ValidateResult {
	if (mode == "gotify" && p.configOK(r.Config)) || (mode == "telegram" && validConfig(r.Config)) {
		return sdk.ValidateResult{Valid: true, Errors: []sdk.FieldError{}}
	}
	return sdk.ValidateResult{Valid: false, Errors: []sdk.FieldError{{Field: "config", Code: "invalid_configuration", Message: "Provider configuration is invalid."}}}
}
func (p *Provider) Health(context.Context) error {
	if p.client == nil || (!p.managed && p.origin == "") {
		return errors.New("provider not configured")
	}
	return nil
}
func failure(id, out, code, msg string) sdk.SendResult {
	return sdk.SendResult{DeliveryID: id, Outcome: out, ReceiptExpected: false, Error: &sdk.DeliveryError{Code: code, Message: msg, Retryable: false}}
}
func (p *Provider) Send(ctx context.Context, r sdk.SendRequest) (sdk.SendResult, error) {
	bad := func(code, msg string) (sdk.SendResult, error) {
		return failure(r.DeliveryID, "rejected", code, msg), nil
	}
	unk := func() (sdk.SendResult, error) {
		return failure(r.DeliveryID, "unknown", "uncertain_provider_result", "Provider submission could not be confirmed."), nil
	}
	if !(mode == "gotify" && p.configOK(r.Config) || mode == "telegram" && validConfig(r.Config)) || !r.ExpiresAt.After(time.Now()) || r.Content.Kind != "text" || r.Content.Template != nil || strings.TrimSpace(r.Content.Text) == "" || !utf8.ValidString(r.Content.Text) || !utf8.ValidString(r.Content.Title) {
		return bad("invalid_request", "Invalid send request.")
	}
	origin := p.origin
	if p.managed {
		origin = val(r.Config, "origin")
	}
	endpoint := origin + "/message"
	data := map[string]any{"message": r.Content.Text, "title": r.Content.Title, "priority": 5}
	if mode == "telegram" {
		if r.Channel != "im" || r.Recipient.Kind != "chat_id" || r.Recipient.Address != val(r.Config, "chat_id") {
			return bad("recipient_not_allowed", "Recipient must match configured chat.")
		}
		text := r.Content.Text
		if r.Content.Title != "" {
			text = r.Content.Title + "\n" + text
		}
		if utf8.RuneCountInString(text) > 4096 || len(text) > 16384 {
			return bad("invalid_length", "Text is too long.")
		}
		endpoint = p.origin + "/bot" + val(r.Config, "bot_token") + "/sendMessage"
		data = map[string]any{"chat_id": r.Recipient.Address, "text": text}
	} else {
		if r.Channel != "webhook" || r.Recipient.Kind != "webhook" || r.Recipient.Address != "default" {
			return bad("recipient_not_allowed", "Recipient must be default.")
		}
		if len(r.Content.Text) > 16384 || len(r.Content.Title) > 256 {
			return bad("invalid_length", "Text is too long.")
		}
	}
	b, _ := json.Marshal(data)
	ctx, cancel := context.WithDeadline(ctx, r.ExpiresAt)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(b))
	if e != nil {
		return bad("invalid_request", "Invalid provider request.")
	}
	req.GetBody = nil // no automatic replay
	req.Header.Set("Content-Type", "application/json")
	if mode == "gotify" {
		req.Header.Set("X-Gotify-Key", val(r.Config, "app_token"))
	}
	resp, e := p.client.Do(req)
	if e != nil {
		return unk()
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil || len(raw) > 65536 {
		return unk()
	}
	if mode == "telegram" {
		var v struct {
			OK        *bool `json:"ok"`
			ErrorCode int   `json:"error_code"`
			Result    struct {
				MessageID int64 `json:"message_id"`
				Chat      struct {
					ID int64 `json:"id"`
				} `json:"chat"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &v) != nil || v.OK == nil {
			return unk()
		}
		if !*v.OK && ((resp.StatusCode == 400 && v.ErrorCode == 400) || (resp.StatusCode == 401 && v.ErrorCode == 401) || (resp.StatusCode == 403 && v.ErrorCode == 403) || (resp.StatusCode == 429 && v.ErrorCode == 429)) {
			return bad("provider_refused", "Provider refused submission.")
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || !*v.OK || v.Result.MessageID <= 0 || strconv.FormatInt(v.Result.Chat.ID, 10) != r.Recipient.Address {
			return unk()
		}
		return sdk.SendResult{DeliveryID: r.DeliveryID, Outcome: "accepted", ProviderMessageID: fmt.Sprintf("%d", v.Result.MessageID)}, nil
	}
	var v struct {
		ID      int64  `json:"id"`
		Message string `json:"message"`
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || json.Unmarshal(raw, &v) != nil || v.ID <= 0 || v.Message != r.Content.Text {
		return unk()
	}
	return sdk.SendResult{DeliveryID: r.DeliveryID, Outcome: "accepted", ProviderMessageID: strconv.FormatInt(v.ID, 10)}, nil
}
