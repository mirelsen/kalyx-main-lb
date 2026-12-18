package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

var sslModes = map[string]bool{
	"off": true, "flexible": true, "full": true, "strict": true,
}

var sslAutomaticModes = map[string]bool{
	"auto": true, "custom": true,
}

type SSLState struct {
	Mode      string
	Automatic string
	Editable  bool
}

type zoneSetting struct {
	ID       string `json:"id"`
	Value    string `json:"value"`
	Editable bool   `json:"editable"`
}

func (c *Client) GetSSL(ctx context.Context, token, zoneID string) (SSLState, error) {
	setting, err := c.readZoneSetting(ctx, token, zoneID, "ssl")
	if err != nil {
		return SSLState{}, err
	}
	state := SSLState{Mode: strings.ToLower(strings.TrimSpace(setting.Value)), Editable: setting.Editable}
	auto, err := c.readZoneSetting(ctx, token, zoneID, "ssl_automatic_mode")
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusBadRequest) {
			return state, nil
		}
		return SSLState{}, err
	}
	state.Automatic = strings.ToLower(strings.TrimSpace(auto.Value))
	return state, nil
}

func (c *Client) SetSSLMode(ctx context.Context, token, zoneID, mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !sslModes[mode] {
		return errors.New("invalid ssl mode")
	}
	_, err := c.patchZoneSetting(ctx, token, zoneID, "ssl", mode)
	return err
}

func (c *Client) SetSSLAutomatic(ctx context.Context, token, zoneID, mode string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if !sslAutomaticModes[mode] {
		return errors.New("invalid ssl automatic mode")
	}
	_, err := c.patchZoneSetting(ctx, token, zoneID, "ssl_automatic_mode", mode)
	return err
}

func (c *Client) readZoneSetting(ctx context.Context, token, zoneID, name string) (zoneSetting, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" || strings.TrimSpace(name) == "" {
		return zoneSetting{}, errors.New("missing zone")
	}
	path := "/zones/" + url.PathEscape(zoneID) + "/settings/" + url.PathEscape(name)
	_, env, err := c.do(ctx, token, http.MethodGet, path, nil)
	if err != nil {
		return zoneSetting{}, err
	}
	return decodeZoneSetting(env.Result)
}

func (c *Client) patchZoneSetting(ctx context.Context, token, zoneID, name, value string) (zoneSetting, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" || strings.TrimSpace(name) == "" {
		return zoneSetting{}, errors.New("missing zone")
	}
	path := "/zones/" + url.PathEscape(zoneID) + "/settings/" + url.PathEscape(name)
	_, env, err := c.do(ctx, token, http.MethodPatch, path, map[string]string{"value": value})
	if err != nil {
		return zoneSetting{}, err
	}
	return decodeZoneSetting(env.Result)
}

func decodeZoneSetting(raw json.RawMessage) (zoneSetting, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return zoneSetting{}, errors.New("cloudflare did not return a setting")
	}
	var item zoneSetting
	if err := json.Unmarshal(raw, &item); err != nil {
		return zoneSetting{}, errors.New("cloudflare setting was not json")
	}
	return item, nil
}
