package dns

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetDNSSettings_WithoutUserAuthReturnsErrorNotRedirect(t *testing.T) {
	h := initDNSSettingsTestData()

	router := mux.NewRouter()
	router.HandleFunc("/dns/settings", h.getDNSSettings).Methods(http.MethodGet)

	req := httptest.NewRequest(http.MethodGet, "/dns/settings", nil)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)

	require.NotEqual(t, http.StatusFound, rr.Code, "must not redirect when auth context is missing")
	require.Empty(t, rr.Header().Get("Location"), "must not set Location on missing auth context")
	assert.NotEqual(t, http.StatusOK, rr.Code)
}
