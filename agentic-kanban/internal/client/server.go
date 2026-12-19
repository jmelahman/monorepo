package client

import (
	"context"
	"encoding/json"
	"net/http"
)

// HarnessVersion mirrors one entry of ServerVersion.Harnesses.
type HarnessVersion struct {
	ID      string `json:"id"`
	Binary  string `json:"binary,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ServerVersion is the response from GET /api/server/version.
type ServerVersion struct {
	Version        string `json:"version"`
	Commit         string `json:"commit,omitempty"`
	Short          string `json:"short,omitempty"`
	PreviousCommit string `json:"previous_commit,omitempty"`
	PreviousShort  string `json:"previous_short,omitempty"`
	DeployedAt     string `json:"deployed_at,omitempty"`
	DeployedBy     string `json:"deployed_by,omitempty"`
	BinPath        string `json:"bin_path,omitempty"`
	HasPrev        bool   `json:"has_prev"`
	Action         string `json:"action,omitempty"`
	// APIVersion is the HTTP API version the server speaks; 0 from a server
	// too old to report one.
	APIVersion   int              `json:"api_version"`
	AgentsBinDir string           `json:"agents_bin_dir,omitempty"`
	Harnesses    []HarnessVersion `json:"harnesses,omitempty"`
}

// ServerDeployArgs is the request body for POST /api/server/deploy.
type ServerDeployArgs struct {
	DryRun bool   `json:"dry_run,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

// ServerDeployResult is the response from POST /api/server/deploy.
type ServerDeployResult struct {
	OldCommit  string `json:"old_commit,omitempty"`
	OldShort   string `json:"old_short,omitempty"`
	NewCommit  string `json:"new_commit"`
	NewShort   string `json:"new_short"`
	Ref        string `json:"ref"`
	BinPath    string `json:"bin_path"`
	PrevPath   string `json:"prev_path,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
	Restarting bool   `json:"restarting,omitempty"`
}

// ServerRollbackResult is the response from POST /api/server/rollback.
type ServerRollbackResult struct {
	OldCommit  string `json:"old_commit,omitempty"`
	OldShort   string `json:"old_short,omitempty"`
	NewCommit  string `json:"new_commit,omitempty"`
	NewShort   string `json:"new_short,omitempty"`
	BinPath    string `json:"bin_path"`
	PrevPath   string `json:"prev_path"`
	Restarting bool   `json:"restarting,omitempty"`
}

// ServerVersion fetches the running server's version and deploy metadata.
func (c *Client) ServerVersion(ctx context.Context) (*ServerVersion, error) {
	raw, err := c.do(ctx, http.MethodGet, "/api/server/version", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var res ServerVersion
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// ServerDeploy calls POST /api/server/deploy to build, smoke-test, swap, and
// restart the live server.
func (c *Client) ServerDeploy(ctx context.Context, args ServerDeployArgs) (*ServerDeployResult, error) {
	raw, err := c.do(ctx, http.MethodPost, "/api/server/deploy", args, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var res ServerDeployResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

// ServerRollback calls POST /api/server/rollback to restore the previous
// server binary and restart.
func (c *Client) ServerRollback(ctx context.Context) (*ServerRollbackResult, error) {
	raw, err := c.do(ctx, http.MethodPost, "/api/server/rollback", nil, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var res ServerRollbackResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return &res, nil
}
