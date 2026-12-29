package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/charmbracelet/crush/internal/backend"
	"github.com/stretchr/testify/require"
)

func TestSharedDataDirectoryReturnsConflict(t *testing.T) {
	t.Parallel()
	c := newTestController()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/workspaces", nil)
	c.handleError(rec, req, fmt.Errorf("opening profile: %w", backend.ErrDataDirectoryInUse))
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), backend.ErrDataDirectoryInUse.Error())
}
