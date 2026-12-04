package stringplanmodifier

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/require"
)

const (
	keyA = "arn:aws:kms:us-east-1:111122223333:key/mrk-a"
	keyB = "arn:aws:kms:us-east-1:111122223333:key/mrk-b"
)

var resourceType = tftypes.Object{AttributeTypes: map[string]tftypes.Type{"encryption_key_id": tftypes.String}}

func rawResource(exists bool) tftypes.Value {
	if !exists {
		return tftypes.NewValue(resourceType, nil)
	}
	return tftypes.NewValue(resourceType, map[string]tftypes.Value{
		"encryption_key_id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
	})
}

func TestRejectChange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		create    bool
		destroy   bool
		state     types.String
		config    types.String
		wantPlan  types.String
		wantError string
	}{
		{name: "create with a key", create: true, state: types.StringNull(), config: types.StringValue(keyA), wantPlan: types.StringValue(keyA)},
		{name: "create without a key", create: true, state: types.StringNull(), config: types.StringNull(), wantPlan: types.StringUnknown()},
		{name: "same key", state: types.StringValue(keyA), config: types.StringValue(keyA), wantPlan: types.StringValue(keyA)},
		{name: "key removed from config keeps current key", state: types.StringValue(keyA), config: types.StringNull(), wantPlan: types.StringValue(keyA)},
		{name: "no key and none configured", state: types.StringNull(), config: types.StringNull(), wantPlan: types.StringNull()},
		{name: "unknown config", state: types.StringValue(keyA), config: types.StringUnknown(), wantPlan: types.StringUnknown()},
		{name: "destroy", destroy: true, state: types.StringValue(keyA), config: types.StringNull(), wantPlan: types.StringNull()},
		{name: "key changed", state: types.StringValue(keyA), config: types.StringValue(keyB), wantError: `encryption_key_id can only be set when the resource is created. Set it back to "` + keyA + `" or remove it from the configuration.`},
		{name: "key added to existing resource", state: types.StringNull(), config: types.StringValue(keyA), wantError: "encryption_key_id can only be set when the resource is created. Remove it from the configuration."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			plan := tt.config
			if tt.config.IsNull() && !tt.destroy {
				plan = types.StringUnknown()
			}
			req := planmodifier.StringRequest{
				Path:        path.Root("encryption_key_id"),
				State:       tfsdk.State{Raw: rawResource(!tt.create)},
				Plan:        tfsdk.Plan{Raw: rawResource(!tt.destroy)},
				StateValue:  tt.state,
				ConfigValue: tt.config,
				PlanValue:   plan,
			}
			resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}

			RejectChange().PlanModifyString(context.Background(), req, resp)

			if tt.wantError != "" {
				require.Len(t, resp.Diagnostics, 1)
				require.Equal(t, tt.wantError, resp.Diagnostics[0].Detail())
				return
			}
			require.False(t, resp.Diagnostics.HasError())
			require.Equal(t, tt.wantPlan, resp.PlanValue)
		})
	}
}
