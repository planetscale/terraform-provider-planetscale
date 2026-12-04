package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	custom_stringplanmodifier "github.com/planetscale/terraform-provider-planetscale/internal/planmodifiers/stringplanmodifier"
	"github.com/stretchr/testify/require"
)

func TestPostgresBranchResource_ParametersPlanModifiers(t *testing.T) {
	t.Parallel()

	r := NewPostgresBranchResource()
	var schemaResp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)

	attr, ok := schemaResp.Schema.Attributes["parameters"]
	require.True(t, ok)

	parametersAttr, ok := attr.(schema.MapAttribute)
	require.True(t, ok)

	require.NotEmpty(t, parametersAttr.PlanModifiers)
}

func TestPostgresBranchResource_EncryptionKeyIDRejectsChangeWithoutReplacement(t *testing.T) {
	t.Parallel()

	r := NewPostgresBranchResource()
	var schemaResp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)

	attr, ok := schemaResp.Schema.Attributes["encryption_key_id"]
	require.True(t, ok)

	keyAttr, ok := attr.(schema.StringAttribute)
	require.True(t, ok)

	require.True(t, keyAttr.Optional)
	require.True(t, keyAttr.Computed)
	require.Equal(t, []planmodifier.String{custom_stringplanmodifier.RejectChange()}, keyAttr.PlanModifiers)
}

func TestPostgresBranchResource_EncryptionKeyIDValidation(t *testing.T) {
	t.Parallel()

	r := NewPostgresBranchResource()
	var schemaResp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)

	keyAttr, ok := schemaResp.Schema.Attributes["encryption_key_id"].(schema.StringAttribute)
	require.True(t, ok)

	testCases := []struct {
		value string
		valid bool
	}{
		{value: "arn:aws:kms:us-east-1:111122223333:key/mrk-1234abcd12ab34cd56ef1234567890ab", valid: true},
		{value: "", valid: false},
		{value: "arn:aws:kms:us-east-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab", valid: false},
		{value: "arn:aws:kms:us-east-1:111122223333:alias/app", valid: false},
		{value: "mrk-1234abcd12ab34cd56ef1234567890ab", valid: false},
	}

	for _, tc := range testCases {
		t.Run(tc.value, func(t *testing.T) {
			req := validator.StringRequest{
				Path:        path.Root("encryption_key_id"),
				ConfigValue: types.StringValue(tc.value),
			}
			var resp validator.StringResponse
			for _, v := range keyAttr.Validators {
				v.ValidateString(context.Background(), req, &resp)
			}
			require.Equal(t, !tc.valid, resp.Diagnostics.HasError())
		})
	}
}

func TestPostgresBranchResource_ClusterSizeValidation(t *testing.T) {
	t.Parallel()

	r := NewPostgresBranchResource()
	var schemaResp resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &schemaResp)

	attr, ok := schemaResp.Schema.Attributes["cluster_size"]
	require.True(t, ok)

	clusterSizeAttr, ok := attr.(schema.StringAttribute)
	require.True(t, ok)

	require.NotEmpty(t, clusterSizeAttr.Validators)

	testCases := []struct {
		value string
		valid bool
	}{
		{value: "PS_5_AWS_X86", valid: true},
		{value: "PS_5_GCP_ARM", valid: true},
		{value: "PS_DEV_AWS_X86", valid: true},
		{value: "M1_10_AWS_AMD_D_METAL_10", valid: true},
		{value: "M7_5760_AWS_INTEL_D_METAL_45000", valid: true},
		{value: "PS_10_AZURE_X86", valid: true},
		{value: "M4_160_AZURE_AMD_D_METAL_480", valid: true},
		{value: "M4_7680_AZURE_INTEL_D_METAL_23040", valid: true},
		{value: "M4_160_D_METAL_460", valid: false},
		{value: "M_160_GCP_AMD_D_METAL_742", valid: false},
		{value: "M_160_GCP_INTEL_D_METAL_742", valid: false},
		{value: "PS_AWS_R6I_2XLARGE", valid: false},
		{value: "PS_1400", valid: false},
		{value: "PS_DEV", valid: false},
		{value: "PS-5", valid: false},
		{value: "PS-5-AWS-X86", valid: false},
		{value: "PS_5_GCP", valid: false},
		{value: "PS_5_AMAZON_X86", valid: false},
		{value: "PS_10_AZURE", valid: false},
		{value: "PS_10_AZ_X86", valid: false},
		{value: "PS_DEV_AWS_x86", valid: false},
		{value: "M_10_AWS_ARM_D_METAL_10", valid: false},
		{value: "M1_10_AWS_ARM", valid: false},
	}

	for _, tc := range testCases {
		t.Run(tc.value, func(t *testing.T) {
			req := validator.StringRequest{
				Path:        path.Root("cluster_size"),
				ConfigValue: types.StringValue(tc.value),
			}
			var resp validator.StringResponse
			for _, v := range clusterSizeAttr.Validators {
				v.ValidateString(context.Background(), req, &resp)
			}

			hasErr := resp.Diagnostics.HasError()
			if tc.valid {
				require.False(t, hasErr)
				return
			}

			require.True(t, hasErr)
			errs := resp.Diagnostics.Errors()
			require.NotEmpty(t, errs)
		})
	}
}
