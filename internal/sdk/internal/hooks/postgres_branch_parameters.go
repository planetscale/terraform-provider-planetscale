package hooks

import (
	"fmt"
	"net/http"
	"regexp"
)

var postgresBranchParametersPathPattern = regexp.MustCompile(
	`^/v1/organizations/[^/]+/databases/[^/]+/branches/[^/]+/parameters$`,
)

type PostgresBranchParametersHook struct{}

var _ sdkInitHook = (*PostgresBranchParametersHook)(nil)

func (h *PostgresBranchParametersHook) SDKInit(baseURL string, client HTTPClient) (string, HTTPClient) {
	if client == nil {
		return baseURL, client
	}

	return baseURL, &postgresBranchParametersClient{client: client}
}

type postgresBranchParametersClient struct {
	client HTTPClient
}

func (c *postgresBranchParametersClient) Do(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil || req.Method != http.MethodGet ||
		!postgresBranchParametersPathPattern.MatchString(req.URL.Path) {
		return c.client.Do(req)
	}

	req = req.Clone(req.Context())
	managed, err := takeTerraformManagedParameters(req)
	if err != nil {
		return nil, fmt.Errorf("decode prior Terraform Postgres parameters: %w", err)
	}

	query := req.URL.Query()
	query.Set("internal", "false")
	req.URL.RawQuery = query.Encode()

	res, err := c.client.Do(req)
	if err != nil || res == nil {
		return res, err
	}
	if res.StatusCode == http.StatusNotFound {
		drainAndClose(res.Body)
		return nil, fmt.Errorf("parameters endpoint returned HTTP %d after the Postgres branch was read", res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return res, nil
	}

	var details []postgresBranchParameterDetail
	if err := decodeAndClose(res.Body, &details); err != nil {
		return nil, fmt.Errorf("decode Postgres branch parameters: %w", err)
	}
	parameters := reconcilePostgresBranchParameters(details, managed)
	return syntheticJSONResponse(req, http.StatusOK, map[string]any{"parameters": parameters})
}

type postgresBranchParameterDetail struct {
	Namespace      string  `json:"namespace"`
	Name           string  `json:"name"`
	Value          *string `json:"value"`
	DefaultValue   *string `json:"default_value"`
	RequiresUpdate string  `json:"requires_update"`
}

func reconcilePostgresBranchParameters(
	details []postgresBranchParameterDetail,
	managed map[string]map[string]string,
) map[string]map[string]string {
	parameters := map[string]map[string]string{}
	for _, detail := range details {
		if detail.Value == nil {
			continue
		}
		_, wasManaged := managed[detail.Namespace][detail.Name]
		isDefault := detail.DefaultValue != nil && *detail.Value == *detail.DefaultValue
		if !wasManaged && (isDefault || detail.RequiresUpdate != "") {
			continue
		}
		if parameters[detail.Namespace] == nil {
			parameters[detail.Namespace] = map[string]string{}
		}
		parameters[detail.Namespace][detail.Name] = *detail.Value
	}
	return parameters
}
