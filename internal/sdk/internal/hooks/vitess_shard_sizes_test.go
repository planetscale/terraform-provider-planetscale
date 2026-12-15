package hooks

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeShardSizesServer struct {
	shards          []customShard
	converted       int
	resizeRequests  []map[string]any
	resizeStates    map[string]string
	nextResizeIndex int
	pages           map[string][]customShard
}

func (f *fakeShardSizesServer) Do(req *http.Request) (*http.Response, error) {
	switch {
	case req.Method == http.MethodGet && req.URL.Path == "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shards":
		if f.pages != nil {
			page := req.URL.Query().Get("page")
			if page == "" {
				page = "1"
			}
			var nextPage, nextPageURL any
			if page == "1" {
				nextPage = 2
				nextPageURL = "https://api.planetscale.com/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shards?page=2&per_page=100"
			}
			return syntheticJSONResponse(req, http.StatusOK, map[string]any{
				"next_page":     nextPage,
				"next_page_url": nextPageURL,
				"data":          f.pages[page],
			})
		}
		return syntheticJSONResponse(req, http.StatusOK, map[string]any{
			"next_page": nil,
			"data":      f.shards,
		})

	case req.Method == http.MethodPost && req.URL.Path == "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shards":
		f.converted++
		f.shards = []customShard{
			{KeyRange: "-80"},
			{KeyRange: "80-"},
		}
		return syntheticJSONResponse(req, http.StatusCreated, map[string]any{
			"data": f.shards,
		})

	case req.Method == http.MethodPost && req.URL.Path == "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shard-resizes":
		var body map[string]any
		if err := decodeAndClose(req.Body, &body); err != nil {
			return nil, err
		}
		f.resizeRequests = append(f.resizeRequests, body)
		f.nextResizeIndex++
		id := "sr" + string(rune('0'+f.nextResizeIndex))
		if f.resizeStates == nil {
			f.resizeStates = map[string]string{}
		}
		if _, ok := f.resizeStates[id]; !ok {
			f.resizeStates[id] = "completed"
		}
		return syntheticJSONResponse(req, http.StatusCreated, map[string]any{
			"id":        id,
			"state":     "resizing",
			"key_range": body["key_range"],
		})

	case req.Method == http.MethodGet && len(req.URL.Path) > len("/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shard-resizes/"):
		id := req.URL.Path[len("/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shard-resizes/"):]
		state := f.resizeStates[id]
		if state == "" {
			state = "completed"
		}
		return syntheticJSONResponse(req, http.StatusOK, map[string]any{
			"id":        id,
			"state":     state,
			"key_range": "-80",
		})
	}

	return syntheticJSONResponse(req, http.StatusNotFound, map[string]string{"message": "not found"})
}

func doShardSizesRequest(t *testing.T, client HTTPClient, method, path string, body any) *http.Response {
	t.Helper()
	var reader io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "https://api.planetscale.com"+path, reader)
	require.NoError(t, err)
	res, err := client.Do(req)
	require.NoError(t, err)
	return res
}

func strPtr(s string) *string { return &s }

func TestVitessShardSizesHookReadPaginatesAndFiltersOverrides(t *testing.T) {
	t.Parallel()

	server := &fakeShardSizesServer{
		pages: map[string][]customShard{
			"1": {
				{KeyRange: "-40", HasOverride: true, OverrideClusterSize: strPtr("PS_20")},
				{KeyRange: "40-80", HasOverride: false},
			},
			"2": {
				{KeyRange: "80-c0", HasOverride: true, OverrideClusterSize: strPtr("PS_40")},
				{KeyRange: "c0-", HasOverride: false},
			},
		},
	}
	_, client := NewVitessShardSizesHook().SDKInit("https://api.planetscale.com", server)

	res := doShardSizesRequest(t, client, http.MethodGet, "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/vitess-shard-sizes", nil)
	require.Equal(t, http.StatusOK, res.StatusCode)

	var got vitessShardSizesResponse
	require.NoError(t, decodeAndClose(res.Body, &got))
	require.Equal(t, map[string]string{
		"-40":   "PS_20",
		"80-c0": "PS_40",
	}, got.ShardClusterSizes)
}

func TestVitessShardSizesHookCreateConvertsAndResizesShards(t *testing.T) {
	t.Parallel()

	server := &fakeShardSizesServer{}
	_, client := NewVitessShardSizesHook().SDKInit("https://api.planetscale.com", server)

	res := doShardSizesRequest(t, client, http.MethodPatch, "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/vitess-shard-sizes", map[string]any{
		"shard_cluster_sizes": map[string]string{
			"-80": "PS_20",
			"80-": "PS_40",
		},
	})
	require.Equal(t, http.StatusOK, res.StatusCode)

	var got vitessShardSizesResponse
	require.NoError(t, decodeAndClose(res.Body, &got))
	require.Equal(t, 1, server.converted)
	require.Equal(t, "sr1,sr2", got.ShardResizeID)
	require.Equal(t, []map[string]any{
		{"key_range": "-80", "cluster_size": "PS_20"},
		{"key_range": "80-", "cluster_size": "PS_40"},
	}, server.resizeRequests)
}

func TestVitessShardSizesHookUpdateDiffsAndResetsRemovedOverrides(t *testing.T) {
	t.Parallel()

	server := &fakeShardSizesServer{
		shards: []customShard{
			{KeyRange: "-80", HasOverride: true, OverrideClusterSize: strPtr("PS_20")},
			{KeyRange: "80-", HasOverride: true, OverrideClusterSize: strPtr("PS_40")},
		},
	}
	_, client := NewVitessShardSizesHook().SDKInit("https://api.planetscale.com", server)

	res := doShardSizesRequest(t, client, http.MethodPut, "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/vitess-shard-sizes", map[string]any{
		"shard_cluster_sizes": map[string]string{
			"-80": "PS_20",
		},
	})
	require.Equal(t, http.StatusOK, res.StatusCode)

	var got vitessShardSizesResponse
	require.NoError(t, decodeAndClose(res.Body, &got))
	require.Zero(t, server.converted)
	require.Equal(t, "sr1", got.ShardResizeID)
	require.Equal(t, []map[string]any{
		{"key_range": "80-", "reset": true},
	}, server.resizeRequests)
}

func TestVitessShardSizesHookUnsetIsNoOp(t *testing.T) {
	t.Parallel()

	server := &fakeShardSizesServer{
		shards: []customShard{
			{KeyRange: "-80", HasOverride: true, OverrideClusterSize: strPtr("PS_20")},
		},
	}
	_, client := NewVitessShardSizesHook().SDKInit("https://api.planetscale.com", server)

	res := doShardSizesRequest(t, client, http.MethodPut, "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/vitess-shard-sizes", map[string]any{
		"shard_cluster_sizes": nil,
	})
	require.Equal(t, http.StatusOK, res.StatusCode)

	var got vitessShardSizesResponse
	require.NoError(t, decodeAndClose(res.Body, &got))
	require.Equal(t, skippedVitessShardResizeID, got.ShardResizeID)
	require.Equal(t, map[string]string{"-80": "PS_20"}, got.ShardClusterSizes)
	require.Empty(t, server.resizeRequests)
}

func TestVitessShardSizesHookPollAggregatesStatesAndErrorsOnCanceled(t *testing.T) {
	t.Parallel()

	server := &fakeShardSizesServer{
		resizeStates: map[string]string{
			"sr1": "queued",
			"sr2": "resizing",
			"sr3": "canceled",
		},
	}
	_, client := NewVitessShardSizesHook().SDKInit("https://api.planetscale.com", server)

	res := doShardSizesRequest(t, client, http.MethodGet, "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shard-resizes/sr1,sr2", nil)
	require.Equal(t, http.StatusOK, res.StatusCode)
	var body map[string]string
	require.NoError(t, decodeAndClose(res.Body, &body))
	require.Equal(t, "resizing", body["state"])

	server.resizeStates["sr2"] = "completed"
	res = doShardSizesRequest(t, client, http.MethodGet, "/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shard-resizes/sr1,sr2", nil)
	require.Equal(t, http.StatusOK, res.StatusCode)
	require.NoError(t, decodeAndClose(res.Body, &body))
	require.Equal(t, "completed", body["state"])

	req, err := http.NewRequest(http.MethodGet, "https://api.planetscale.com/v1/organizations/org/databases/db/branches/main/keyspaces/shop/shard-resizes/sr3", http.NoBody)
	require.NoError(t, err)
	_, err = client.Do(req)
	require.ErrorContains(t, err, "was canceled")
}
