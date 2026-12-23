package client

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jmelahman/kanban/internal/disk"
)

// ClearDiskArgs names items to clear, or a free space target.
type ClearDiskArgs struct {
	Items   []string `json:"items,omitempty"`
	UntilGB float64  `json:"until_gb,omitempty"`
	DryRun  bool     `json:"dry_run,omitempty"`
}

// DiskReport lists what takes disk space and whether it may be cleared.
func (c *Client) DiskReport(ctx context.Context) (disk.Result, error) {
	return c.disk(ctx, http.MethodGet, "/api/disk", nil)
}

// ClearDisk asks the server to clear; the server decides what may go.
func (c *Client) ClearDisk(ctx context.Context, args ClearDiskArgs) (disk.Result, error) {
	return c.disk(ctx, http.MethodPost, "/api/disk/clear", args)
}

func (c *Client) disk(ctx context.Context, method, path string, body any) (disk.Result, error) {
	var res disk.Result
	raw, err := c.do(ctx, method, path, body, http.StatusOK)
	if err != nil {
		return res, err
	}
	err = json.Unmarshal(raw, &res)
	return res, err
}
