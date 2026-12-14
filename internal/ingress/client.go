package ingress

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type Controller interface {
	Enable(context.Context) error
	Disable(context.Context) error
	Heartbeat(context.Context) error
	Status(context.Context) (Status, error)
}

type Client struct {
	endpoint string
	http     *http.Client
}

func NewClient(endpoint string) (*Client, error) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if !strings.HasPrefix(endpoint, "http://") {
		return nil, errors.New("ingress: control endpoint must use internal HTTP")
	}
	return &Client{endpoint: endpoint, http: &http.Client{Timeout: 3 * time.Second}}, nil
}

func (c *Client) Enable(ctx context.Context) error {
	return c.post(ctx, "/internal/enable")
}

func (c *Client) Disable(ctx context.Context) error {
	return c.post(ctx, "/internal/disable")
}

func (c *Client) Heartbeat(ctx context.Context) error {
	return c.post(ctx, "/internal/heartbeat")
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/internal/status", nil)
	if err != nil {
		return Status{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Status{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{}, errors.New("ingress: status unavailable")
	}
	var status Status
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return Status{}, err
	}
	return status, nil
}

func (c *Client) post(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+path, bytes.NewReader(nil))
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("ingress: requested state was not applied")
	}
	return nil
}
