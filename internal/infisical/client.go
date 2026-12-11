// Package infisical reads Infisical secrets through a cURL copied from the web UI.
// It only ever issues GET requests against a fixed endpoint allowlist.
package infisical

import (
	"context"
	"errors"
)

var ErrNotImplemented = errors.New("not implemented")

type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type Environment struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Secret struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Path    string `json:"path,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// Client talks to one Infisical instance using the headers of a copied cURL.
type Client struct{}

func New(curlText string) (*Client, error) { return nil, ErrNotImplemented }

func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	return nil, ErrNotImplemented
}

func (c *Client) Environments(ctx context.Context, project string) ([]Environment, error) {
	return nil, ErrNotImplemented
}

func (c *Client) Folders(ctx context.Context, project, env, path string) ([]Folder, error) {
	return nil, ErrNotImplemented
}

func (c *Client) Secrets(ctx context.Context, project, env, path string, opts SecretOptions) ([]Secret, error) {
	return nil, ErrNotImplemented
}

type SecretOptions struct {
	Values    bool
	Recursive bool
}
