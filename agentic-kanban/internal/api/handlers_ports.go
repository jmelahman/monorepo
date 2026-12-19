package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
)

// Ports

func (h *handlers) listPorts(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	ports, err := h.store.ListPorts(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, ports)
}

type createPortReq struct {
	Label         string `json:"label"`
	ContainerPort int    `json:"container_port"`
}

func (h *handlers) createPort(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[createPortReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.ContainerPort <= 0 {
		h.httpError(w, errors.New("container_port required"), 400)
		return
	}
	if err := h.ensurePortProxy(r.Context(), sess, req.Label, req.ContainerPort); err != nil {
		h.httpError(w, err, 500)
		return
	}
	ports, _ := h.store.ListPorts(r.Context(), id)
	writeJSON(w, 201, ports)
}

func (h *handlers) deletePort(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := h.store.DeletePort(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ensurePortProxy records a port a session's task listens on. Sessions share
// the host's network, so the host port is the task's own port and there is
// nothing to forward.
func (h *handlers) ensurePortProxy(ctx context.Context, sess *db.Session, label string, containerPort int) error {
	existing, _ := h.store.ListPorts(ctx, sess.ID)
	for _, p := range existing {
		if p.ContainerPort == containerPort {
			if !p.ProxyActive {
				return h.startProxy(ctx, sess, p)
			}
			return nil
		}
	}
	p := &db.PortAllocation{SessionID: sess.ID, Label: label, ContainerPort: containerPort, HostPort: containerPort}
	if err := h.store.CreatePort(ctx, p); err != nil {
		return err
	}
	return h.startProxy(ctx, sess, *p)
}

func (h *handlers) startProxy(ctx context.Context, sess *db.Session, p db.PortAllocation) error {
	if sess.ContainerID == nil || *sess.ContainerID == "" {
		return errors.New("session not running")
	}
	if err := h.store.SetPortActive(ctx, p.ID, true); err != nil {
		return err
	}
	board, _ := h.boardForSession(ctx, sess)
	var boardID *int64
	if board != nil {
		boardID = &board.ID
	}
	h.hooks.Fire(boardID, hooks.EventPortExposed, map[string]string{
		"session_id":     strconv.FormatInt(sess.ID, 10),
		"label":          p.Label,
		"container_port": strconv.Itoa(p.ContainerPort),
		"host_port":      strconv.Itoa(p.HostPort),
	})
	return nil
}
