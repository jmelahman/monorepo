package api_test

import (
	"fmt"
	"net/http"
	"testing"
)

func TestStaffSendUnknownAndEmpty(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Staff")
	e.initBoardFiles("Staff", nil)
	path := fmt.Sprintf("/api/boards/%d/staff/scout/send", b.ID)

	assertStatus(t, e.post(path, map[string]string{"text": "scope fix-bug"}), http.StatusNotFound)
	assertStatus(t, e.post(path, map[string]string{"text": "   "}), http.StatusBadRequest)
}
