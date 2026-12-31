package pocketaide

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

const appUpdatesPath = "/api/external/app-updates"

var (
	installationIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
	updateIDPattern       = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// AppUpdateStart names one of the owner's installations and one published version.
type AppUpdateStart struct {
	InstallationID string `json:"installation_id"`
	VersionCode    int64  `json:"version_code"`
	Requester      string `json:"requester"`
}

// Validate refuses a malformed request before it is sent.
func (in AppUpdateStart) Validate() error {
	if !installationIDPattern.MatchString(in.InstallationID) {
		return apiError("installation_id must be one returned by pocket_aide_app_update_get")
	}
	if in.VersionCode <= 0 {
		return apiError("version_code must be a positive integer")
	}
	return ValidateRequester(in.Requester)
}

// AppUpdates reads the owner's installations, the newest release and recent updates, or one update when id is set.
func (c *Client) AppUpdates(ctx context.Context, id string) (map[string]any, error) {
	path := appUpdatesPath
	if id != "" {
		if !updateIDPattern.MatchString(id) {
			return nil, apiError("update_id must be one returned by pocket_aide_app_update_start")
		}
		path += "/" + id
	}
	return c.appUpdate(ctx, http.MethodGet, path, nil)
}

// StartAppUpdate asks the app on one installation to update itself; the phone's own confirmation still decides.
func (c *Client) StartAppUpdate(ctx context.Context, in AppUpdateStart) (map[string]any, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	in.Requester = strings.TrimSpace(in.Requester)
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, apiError(err.Error())
	}
	return c.appUpdate(ctx, http.MethodPost, appUpdatesPath, raw)
}

func (c *Client) appUpdate(ctx context.Context, method, path string, body []byte) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, apiError(err.Error())
	}
	token, err := readToken(c.tokenFile)
	if err != nil {
		return nil, apiError(err.Error())
	}
	req.Header.Set("authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, apiError("request failed: " + err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
	case http.StatusUnauthorized:
		return nil, apiError("PocketAide did not accept this server's service account (401) — is it registered as a caller in PocketAide?")
	default:
		return nil, apiError(appUpdateRefusal(resp))
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, apiError("unreadable response: " + err.Error())
	}
	return out, nil
}

func appUpdateRefusal(resp *http.Response) string {
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
	switch {
	case body.Code == "not_found":
		return "no such installation, release or update belongs to this owner (not_found)"
	case body.Code != "":
		return fmt.Sprintf("%s (%s)", body.Error, body.Code)
	case resp.StatusCode == http.StatusNotFound:
		return "PocketAide has no app update endpoint (404) — deploy a PocketAide that has it"
	default:
		return fmt.Sprintf("PocketAide returned %d", resp.StatusCode)
	}
}

// AppUpdates always fails with the configured reason.
func (u *Unavailable) AppUpdates(context.Context, string) (map[string]any, error) {
	return nil, unavailable(u.reason)
}

// StartAppUpdate always fails with the configured reason.
func (u *Unavailable) StartAppUpdate(context.Context, AppUpdateStart) (map[string]any, error) {
	return nil, unavailable(u.reason)
}
