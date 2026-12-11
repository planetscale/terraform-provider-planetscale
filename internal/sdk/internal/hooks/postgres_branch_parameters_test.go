package hooks

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPostgresBranchParametersRefreshesAppliedSettings(t *testing.T) {
	t.Parallel()

	const endpoint = "https://api.planetscale.com/v1/organizations/acme/databases/db/branches/br_123/parameters"
	const userAgent = "terraform-provider-planetscale/test"
	hook := &PostgresBranchParametersHook{}
	_, client := hook.SDKInit("https://api.planetscale.com", testHTTPClient(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, url.Values{"internal": {"false"}}, req.URL.Query())
		require.Equal(t, userAgent, req.UserAgent())
		return &http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(strings.NewReader(`[
				{"namespace":"pgconf","name":"max_connections","value":"25","default_value":"25"},
				{"namespace":"pgconf","name":"work_mem","value":"4MB","default_value":"4MB"},
				{"namespace":"pgbouncer","name":"default_pool_size","value":"42","default_value":"20"},
				{"namespace":"pgconf","name":"locked_setting","value":"17","default_value":"16","requires_update":"cluster"},
				{"namespace":"pgconf","name":"unset_setting","value":null,"default_value":null}
			]`)),
		}, nil
	}))

	query := url.Values{terraformManagedParametersQuery: {`{"pgconf":{"max_connections":"25"},"patroni":{"slots":"cdc_slot"}}`}}
	req, err := http.NewRequest(http.MethodGet, endpoint+"?"+query.Encode(), nil)
	require.NoError(t, err)
	req.Header.Set("User-Agent", userAgent)

	res, err := client.Do(req)
	require.NoError(t, err)
	var state struct {
		Parameters map[string]map[string]string `json:"parameters"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&state))
	require.NoError(t, res.Body.Close())
	require.Equal(t, map[string]map[string]string{
		"pgconf":    {"max_connections": "25"},
		"pgbouncer": {"default_pool_size": "42"},
	}, state.Parameters)
}

func TestPostgresBranchParametersMissingDoesNotSignalMissingBranch(t *testing.T) {
	t.Parallel()

	hook := &PostgresBranchParametersHook{}
	_, client := hook.SDKInit("https://api.planetscale.com", testHTTPClient(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	}))
	req, err := http.NewRequest(http.MethodGet, "https://api.planetscale.com/v1/organizations/acme/databases/db/branches/br_123/parameters", nil)
	require.NoError(t, err)

	res, err := client.Do(req)
	require.Nil(t, res)
	require.ErrorContains(t, err, "parameters endpoint returned HTTP 404")
}
