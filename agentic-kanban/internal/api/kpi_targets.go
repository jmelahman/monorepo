package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// kpiTargetMax is the highest target each KPI takes, in the KPI's own unit.
// The lowest is just above 0, or 0 for a KPI that can be there.
var kpiTargetMax = map[string]float64{
	kpiCost:      10_000,            // US dollars a ticket
	kpiSpeed:     90 * 24 * 60 * 60, // seconds
	kpiFirstPass: 1,
	kpiFollowUp:  1,
	kpiFriction:  60, // minutes an hour
}

type kpiTargetsView struct {
	Targets map[string]*float64 `json:"targets"`
}

func checkKPITargets(changes map[string]*float64) error {
	if len(changes) == 0 {
		return errors.New("nothing to change: give targets")
	}
	for _, id := range slices.Sorted(maps.Keys(changes)) {
		highest, ok := kpiTargetMax[id]
		if !ok {
			return fmt.Errorf("unknown KPI %q: want one of %s", id, strings.Join(slices.Sorted(maps.Keys(kpiTargetMax)), ", "))
		}
		v := changes[id]
		if v == nil {
			continue
		}
		if *v < 0 || *v > highest || (*v == 0 && (id == kpiCost || id == kpiSpeed)) {
			return fmt.Errorf("the target for %s must be above 0 and at most %s", id, strconv.FormatFloat(highest, 'f', -1, 64))
		}
	}
	return nil
}

func (h *handlers) kpiTargets(w http.ResponseWriter, r *http.Request) {
	h.writeKPITargets(r.Context(), w)
}

func (h *handlers) writeKPITargets(ctx context.Context, w http.ResponseWriter) {
	stored, err := h.store.KPITargets(ctx)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	v := kpiTargetsView{Targets: map[string]*float64{}}
	for id := range kpiTargetMax {
		v.Targets[id] = nil
		if target, ok := stored[id]; ok {
			v.Targets[id] = &target
		}
	}
	writeJSON(w, http.StatusOK, v)
}

// setKPITargets changes the targets it is given; a null removes one. Only the
// user may: whoever is measured by a target must not move it.
func (h *handlers) setKPITargets(w http.ResponseWriter, r *http.Request) {
	req, err := decodeBody[struct {
		Targets map[string]*float64 `json:"targets"`
	}](r)
	if err == nil {
		err = checkKPITargets(req.Targets)
	}
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if err := userOnly(r, "change the Insights targets"); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	if err := h.store.ChangeKPITargets(r.Context(), req.Targets); err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	h.invalidateInsights()
	h.writeKPITargets(r.Context(), w)
}
