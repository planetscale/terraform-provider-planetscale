package hooks

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const skippedVitessShardResizeID = "__speakeasy_skipped_shard_resize__"

var (
	vitessShardSizesPathPattern  = regexp.MustCompile(`^(/v1/organizations/[^/]+/databases/[^/]+/branches/[^/]+/keyspaces/[^/]+)/vitess-shard-sizes$`)
	vitessShardResizePathPattern = regexp.MustCompile(`^(/v1/organizations/[^/]+/databases/[^/]+/branches/[^/]+/keyspaces/[^/]+/shard-resizes)/([^/]+)$`)
)

// VitessShardSizesHook implements the per-shard cluster size operations that
// overlay-terraform-vitess-keyspace-shard-sizes.yaml defines on top of the
// shards and shard-resizes endpoints.
type VitessShardSizesHook struct{}

var _ sdkInitHook = (*VitessShardSizesHook)(nil)

func NewVitessShardSizesHook() *VitessShardSizesHook {
	return &VitessShardSizesHook{}
}

func (h *VitessShardSizesHook) SDKInit(baseURL string, client HTTPClient) (string, HTTPClient) {
	if client == nil {
		return baseURL, client
	}

	return baseURL, &vitessShardSizesClient{client: client}
}

type vitessShardSizesClient struct {
	client HTTPClient
}

type customShard struct {
	KeyRange            string  `json:"key_range"`
	OverrideClusterSize *string `json:"override_cluster_size"`
	HasOverride         bool    `json:"has_override"`
}

type vitessShardSizeChange struct {
	keyRange    string
	clusterSize string
	reset       bool
}

type vitessShardSizesResponse struct {
	ShardClusterSizes map[string]string `json:"shard_cluster_sizes"`
	ShardResizeID     string            `json:"shard_resize_id,omitempty"`
}

func (c *vitessShardSizesClient) Do(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return c.client.Do(req)
	}

	if matches := vitessShardSizesPathPattern.FindStringSubmatch(req.URL.Path); matches != nil {
		keyspacePath := matches[1]
		switch req.Method {
		case http.MethodGet:
			return c.read(req, keyspacePath)
		case http.MethodPatch:
			return c.apply(req, keyspacePath, false)
		case http.MethodPut:
			return c.apply(req, keyspacePath, true)
		}
	}

	if req.Method == http.MethodGet {
		if matches := vitessShardResizePathPattern.FindStringSubmatch(req.URL.Path); matches != nil {
			return c.shardResizeStatus(req, matches[1], strings.Split(matches[2], ","))
		}
	}

	return c.client.Do(req)
}

func (c *vitessShardSizesClient) read(req *http.Request, keyspacePath string) (*http.Response, error) {
	_, overrides, res, err := c.fetchCustomShards(req, keyspacePath)
	if err != nil || res != nil {
		return res, err
	}

	return syntheticJSONResponse(req, http.StatusOK, vitessShardSizesResponse{ShardClusterSizes: overrides})
}

func (c *vitessShardSizesClient) apply(req *http.Request, keyspacePath string, replace bool) (*http.Response, error) {
	var body struct {
		ShardClusterSizes map[string]string `json:"shard_cluster_sizes"`
	}
	if err := decodeAndClose(req.Body, &body); err != nil {
		return nil, fmt.Errorf("decode Vitess shard sizes request: %w", err)
	}

	shards, overrides, res, err := c.fetchCustomShards(req, keyspacePath)
	if err != nil || res != nil {
		return res, err
	}

	if body.ShardClusterSizes == nil {
		return syntheticJSONResponse(req, http.StatusOK, vitessShardSizesResponse{
			ShardClusterSizes: overrides,
			ShardResizeID:     skippedVitessShardResizeID,
		})
	}

	if len(shards) == 0 {
		if len(body.ShardClusterSizes) == 0 {
			return syntheticJSONResponse(req, http.StatusOK, vitessShardSizesResponse{
				ShardClusterSizes: map[string]string{},
				ShardResizeID:     skippedVitessShardResizeID,
			})
		}

		res, err := sendDerivedRequest(c.client, req, http.MethodPost, keyspacePath+"/shards", nil)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
			return res, nil
		}
		drainAndClose(res.Body)

		_, overrides, res, err = c.fetchCustomShards(req, keyspacePath)
		if err != nil || res != nil {
			return res, err
		}
	}

	changes := vitessShardSizeChanges(overrides, body.ShardClusterSizes, replace)
	if len(changes) == 0 {
		return syntheticJSONResponse(req, http.StatusOK, vitessShardSizesResponse{
			ShardClusterSizes: body.ShardClusterSizes,
			ShardResizeID:     skippedVitessShardResizeID,
		})
	}

	ids := make([]string, 0, len(changes))
	for _, change := range changes {
		payload := map[string]any{"key_range": change.keyRange}
		if change.reset {
			payload["reset"] = true
		} else {
			payload["cluster_size"] = change.clusterSize
		}

		res, err := sendDerivedRequest(c.client, req, http.MethodPost, keyspacePath+"/shard-resizes", payload)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
			return res, nil
		}

		var created struct {
			ID string `json:"id"`
		}
		if err := decodeAndClose(res.Body, &created); err != nil {
			return nil, fmt.Errorf("decode shard resize response for %s: %w", change.keyRange, err)
		}
		if created.ID == "" {
			return nil, fmt.Errorf("shard resize response for %s has no ID", change.keyRange)
		}
		ids = append(ids, created.ID)
	}

	return syntheticJSONResponse(req, http.StatusOK, vitessShardSizesResponse{
		ShardClusterSizes: body.ShardClusterSizes,
		ShardResizeID:     strings.Join(ids, ","),
	})
}

func (c *vitessShardSizesClient) shardResizeStatus(req *http.Request, resizesPath string, ids []string) (*http.Response, error) {
	id := strings.Join(ids, ",")
	if id == skippedVitessShardResizeID {
		return syntheticJSONResponse(req, http.StatusOK, map[string]string{"id": id, "state": "completed"})
	}

	state := "completed"
	for _, resizeID := range ids {
		res, err := sendDerivedRequest(c.client, req, http.MethodGet, resizesPath+"/"+resizeID, nil)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			return res, nil
		}

		var resize struct {
			State    string `json:"state"`
			KeyRange string `json:"key_range"`
		}
		if err := decodeAndClose(res.Body, &resize); err != nil {
			return nil, fmt.Errorf("decode shard resize %s: %w", resizeID, err)
		}

		switch resize.State {
		case "completed", "queued":
		case "canceled":
			return nil, fmt.Errorf("shard resize %s for shard %s was canceled before it completed", resizeID, resize.KeyRange)
		default:
			state = resize.State
		}
	}

	return syntheticJSONResponse(req, http.StatusOK, map[string]string{"id": id, "state": state})
}

func (c *vitessShardSizesClient) fetchCustomShards(req *http.Request, keyspacePath string) ([]customShard, map[string]string, *http.Response, error) {
	path := keyspacePath + "/shards"
	rawQuery := "per_page=100"

	var allShards []customShard
	for {
		res, err := sendDerivedRequestWithQuery(c.client, req, http.MethodGet, path, rawQuery, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		if res.StatusCode == http.StatusNotFound {
			drainAndClose(res.Body)
			return nil, nil, nil, fmt.Errorf("GET %s returned HTTP 404; refusing to treat the keyspace as missing", path)
		}
		if res.StatusCode != http.StatusOK {
			return nil, nil, res, nil
		}

		var page struct {
			NextPageURL *string       `json:"next_page_url"`
			Data        []customShard `json:"data"`
		}
		if err := decodeAndClose(res.Body, &page); err != nil {
			return nil, nil, nil, fmt.Errorf("decode custom shards response: %w", err)
		}

		allShards = append(allShards, page.Data...)

		if page.NextPageURL == nil || *page.NextPageURL == "" {
			break
		}
		nextURL, err := url.Parse(*page.NextPageURL)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("parse custom shards next_page: %w", err)
		}
		path = nextURL.Path
		rawQuery = nextURL.RawQuery
	}

	overrides := map[string]string{}
	for _, shard := range allShards {
		if shard.HasOverride && shard.OverrideClusterSize != nil {
			overrides[shard.KeyRange] = *shard.OverrideClusterSize
		}
	}

	return allShards, overrides, nil, nil
}

func sendDerivedRequestWithQuery(client HTTPClient, req *http.Request, method string, path string, rawQuery string, body any) (*http.Response, error) {
	apiReq := req.Clone(req.Context())
	apiReq.Method = method
	apiReq.URL.Path = path
	apiReq.URL.RawPath = ""
	apiReq.URL.RawQuery = rawQuery
	apiReq.Body = http.NoBody
	apiReq.GetBody = nil
	apiReq.ContentLength = 0
	if body != nil {
		if err := replaceRequestBody(apiReq, body); err != nil {
			return nil, err
		}
	}

	res, err := client.Do(apiReq)
	if err == nil && res == nil {
		err = fmt.Errorf("%s %s returned no response", method, path)
	}
	return res, err
}

func vitessShardSizeChanges(overrides map[string]string, desired map[string]string, replace bool) []vitessShardSizeChange {
	var changes []vitessShardSizeChange

	desiredKeys := make([]string, 0, len(desired))
	for k := range desired {
		desiredKeys = append(desiredKeys, k)
	}
	sort.Strings(desiredKeys)

	for _, keyRange := range desiredKeys {
		size := desired[keyRange]
		if current, ok := overrides[keyRange]; ok && current == size {
			continue
		}
		changes = append(changes, vitessShardSizeChange{
			keyRange:    keyRange,
			clusterSize: size,
		})
	}

	if replace {
		overrideKeys := make([]string, 0, len(overrides))
		for k := range overrides {
			overrideKeys = append(overrideKeys, k)
		}
		sort.Strings(overrideKeys)

		for _, keyRange := range overrideKeys {
			if _, ok := desired[keyRange]; !ok {
				changes = append(changes, vitessShardSizeChange{
					keyRange: keyRange,
					reset:    true,
				})
			}
		}
	}

	return changes
}
