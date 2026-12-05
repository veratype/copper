package netbox

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to the NetBox REST API (token auth).
type Client struct {
	BaseURL  string
	Token    string
	Insecure bool
	HTTP     *http.Client
}

func NewClient(baseURL, token string, insecure bool) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // operator opt-in for lab NetBox
	}
	return &Client{
		BaseURL:  baseURL,
		Token:    strings.TrimSpace(token),
		Insecure: insecure,
		HTTP:     &http.Client{Timeout: 60 * time.Second, Transport: tr},
	}
}

type Device struct {
	ID           int64          `json:"id"`
	Name         string         `json:"name"`
	Display      string         `json:"display"`
	AssetTag     string         `json:"asset_tag"`
	Serial       string         `json:"serial"`
	PrimaryIP4   *IPBrief       `json:"primary_ip4"`
	OOBIP        *IPBrief       `json:"oob_ip"`
	CustomFields map[string]any `json:"custom_fields"`
	Tags         []Tag          `json:"tags"`
}

type IPBrief struct {
	ID      int64  `json:"id"`
	Address string `json:"address"`
}

type Tag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type Interface struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	MACAddress string `json:"mac_address"`
	MgmtOnly   bool   `json:"mgmt_only"`
	Device     struct {
		ID int64 `json:"id"`
	} `json:"device"`
	// NetBox 4.x may expose MAC via primary_mac_address instead of mac_address.
	PrimaryMAC *struct {
		MACAddress string `json:"mac_address"`
	} `json:"primary_mac_address"`
}

func (iface Interface) ResolvedMAC() string {
	if m := strings.TrimSpace(iface.MACAddress); m != "" {
		return m
	}
	if iface.PrimaryMAC != nil {
		return strings.TrimSpace(iface.PrimaryMAC.MACAddress)
	}
	return ""
}

type IPAddress struct {
	ID                int64  `json:"id"`
	Address           string `json:"address"`
	AssignedObjectType string `json:"assigned_object_type"`
	AssignedObjectID  int64  `json:"assigned_object_id"`
	Device            *struct {
		ID int64 `json:"id"`
	} `json:"device"`
}

type DeviceFilter struct {
	Site   string
	Tag    string
	Role   string
	Status string
}

type listResp[T any] struct {
	Count   int     `json:"count"`
	Next    *string `json:"next"`
	Results []T     `json:"results"`
}

func (c *Client) ListDevices(ctx context.Context, f DeviceFilter) ([]Device, error) {
	q := url.Values{}
	q.Set("limit", "200")
	if s := strings.TrimSpace(f.Status); s != "" {
		q.Set("status", s)
	}
	if s := strings.TrimSpace(f.Site); s != "" {
		q.Set("site", s)
	}
	if s := strings.TrimSpace(f.Tag); s != "" {
		q.Set("tag", s)
	}
	if s := strings.TrimSpace(f.Role); s != "" {
		q.Set("role", s)
	}
	path := "/api/dcim/devices/?" + q.Encode()
	var out []Device
	for path != "" {
		var page listResp[Device]
		next, err := c.getJSON(ctx, path, &page)
		if err != nil {
			return nil, err
		}
		out = append(out, page.Results...)
		path = next
	}
	return out, nil
}

// ListInterfaces returns interfaces for the given device IDs (batched).
func (c *Client) ListInterfaces(ctx context.Context, deviceIDs []int64) ([]Interface, error) {
	if len(deviceIDs) == 0 {
		return nil, nil
	}
	var out []Interface
	for _, chunk := range chunkInt64(deviceIDs, 50) {
		q := url.Values{}
		q.Set("limit", "200")
		q.Set("device_id", joinInt64(chunk))
		path := "/api/dcim/interfaces/?" + q.Encode()
		for path != "" {
			var page listResp[Interface]
			next, err := c.getJSON(ctx, path, &page)
			if err != nil {
				return nil, err
			}
			out = append(out, page.Results...)
			path = next
		}
	}
	return out, nil
}

// ListIPAddresses returns IPs assigned to the given devices (batched).
func (c *Client) ListIPAddresses(ctx context.Context, deviceIDs []int64) ([]IPAddress, error) {
	if len(deviceIDs) == 0 {
		return nil, nil
	}
	var out []IPAddress
	for _, chunk := range chunkInt64(deviceIDs, 50) {
		q := url.Values{}
		q.Set("limit", "200")
		q.Set("device_id", joinInt64(chunk))
		path := "/api/ipam/ip-addresses/?" + q.Encode()
		for path != "" {
			var page listResp[IPAddress]
			next, err := c.getJSON(ctx, path, &page)
			if err != nil {
				// Older NetBox may not support device_id on IPs — fall back empty.
				if strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "404") {
					return out, nil
				}
				return nil, err
			}
			out = append(out, page.Results...)
			path = next
		}
	}
	return out, nil
}

// getJSON GETs path (absolute path or full next URL). Returns relative/absolute next path for pagination.
func (c *Client) getJSON(ctx context.Context, pathOrURL string, dest any) (nextPath string, err error) {
	if c.BaseURL == "" {
		return "", fmt.Errorf("netbox base URL is empty")
	}
	if c.Token == "" {
		return "", fmt.Errorf("netbox API token is empty")
	}
	reqURL := pathOrURL
	if strings.HasPrefix(pathOrURL, "/") {
		reqURL = c.BaseURL + pathOrURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Token "+c.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300] + "…"
		}
		return "", fmt.Errorf("netbox %s: HTTP %d %s", req.URL.Path, resp.StatusCode, msg)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return "", fmt.Errorf("decode netbox response: %w", err)
	}
	// Extract next from body without a second unmarshal when possible.
	var page struct {
		Next *string `json:"next"`
	}
	_ = json.Unmarshal(body, &page)
	if page.Next == nil || *page.Next == "" {
		return "", nil
	}
	next := *page.Next
	if u, err := url.Parse(next); err == nil && u.IsAbs() {
		// Keep path+query so BaseURL host stays authoritative when next has a different host.
		return u.RequestURI(), nil
	}
	return next, nil
}

func chunkInt64(ids []int64, n int) [][]int64 {
	if n <= 0 {
		n = 50
	}
	var out [][]int64
	for i := 0; i < len(ids); i += n {
		j := i + n
		if j > len(ids) {
			j = len(ids)
		}
		out = append(out, ids[i:j])
	}
	return out
}

func joinInt64(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}
