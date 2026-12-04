package stringplanmodifier

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
)

var _ planmodifier.String = StringRejectChangePlanModifier{}

// StringRejectChangePlanModifier fails the plan when a create-only value
// changes on an existing resource, instead of replacing the resource.
type StringRejectChangePlanModifier struct{}

// Description describes the plan modification in plain text formatting.
func (m StringRejectChangePlanModifier) Description(_ context.Context) string {
	return "Can only be set when the resource is created."
}

// MarkdownDescription describes the plan modification in Markdown formatting.
func (m StringRejectChangePlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

// PlanModifyString performs the plan modification.
func (m StringRejectChangePlanModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}

	// The attribute is Optional+Computed: leaving it out of the configuration
	// keeps the current value.
	if req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
		return
	}

	if req.ConfigValue.Equal(req.StateValue) {
		return
	}

	fix := "Remove it from the configuration."
	if !req.StateValue.IsNull() && !req.StateValue.IsUnknown() {
		fix = fmt.Sprintf("Set it back to %q or remove it from the configuration.", req.StateValue.ValueString())
	}
	resp.Diagnostics.AddAttributeError(
		req.Path,
		"Value can't be changed after creation",
		fmt.Sprintf("%s can only be set when the resource is created. %s", req.Path, fix),
	)
}

// RejectChange returns a plan modifier that fails the plan when the value
// changes on an existing resource.
func RejectChange() planmodifier.String {
	return StringRejectChangePlanModifier{}
}
