// Copyright 2026 The Casdoor Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type fieldType int

const (
	stringField fieldType = iota
	boolField
	intField
	floatField
	stringListField
	stringMapField
	objectListField
)

type field struct {
	name        string
	key         string
	typ         fieldType
	description string

	required       bool
	forceNew       bool
	computed       bool
	sensitive      bool
	writeOnly      bool
	fallback       string
	preserveNested bool

	listValidators []validator.List
	listModifiers  []planmodifier.List

	fields []field
}

func str(name, key, description string) field {
	return field{name: name, key: key, typ: stringField, description: description}
}

func boolean(name, key, description string) field {
	return field{name: name, key: key, typ: boolField, description: description}
}

func integer(name, key, description string) field {
	return field{name: name, key: key, typ: intField, description: description}
}

func float(name, key, description string) field {
	return field{name: name, key: key, typ: floatField, description: description}
}

func strList(name, key, description string) field {
	return field{name: name, key: key, typ: stringListField, description: description}
}

func strMap(name, key, description string) field {
	return field{name: name, key: key, typ: stringMapField, description: description}
}

func objList(name, key, description string, fields ...field) field {
	return field{name: name, key: key, typ: objectListField, description: description, fields: fields}
}

func (f field) req() field {
	f.required = true
	return f
}

func (f field) replace() field {
	f.forceNew = true
	return f
}

func (f field) readOnly() field {
	f.computed = true
	return f
}

func (f field) secret() field {
	f.sensitive = true
	return f
}

func (f field) password() field {
	f.sensitive = true
	f.writeOnly = true
	return f
}

func (f field) defaults(value string) field {
	f.fallback = value
	return f
}

// keepNested keeps the value Casdoor has for an unset attribute of an object
// list instead of writing a default. Use it for lists whose entries carry
// values that the configuration does not need to repeat, such as the CSS of
// Casdoor's default sign-in items.
func (f field) keepNested() field {
	f.preserveNested = true
	return f
}

func (f field) nonEmpty() field {
	return f.listValidator(nonEmptyListValidator{})
}

func (f field) listValidator(v validator.List) field {
	f.listValidators = append(append([]validator.List(nil), f.listValidators...), v)
	return f
}

func (f field) listPlanModifier(m planmodifier.List) field {
	f.listModifiers = append(append([]planmodifier.List(nil), f.listModifiers...), m)
	return f
}

func (f field) attrType() attr.Type {
	switch f.typ {
	case boolField:
		return types.BoolType
	case intField:
		return types.Int64Type
	case floatField:
		return types.Float64Type
	case stringListField:
		return types.ListType{ElemType: types.StringType}
	case stringMapField:
		return types.MapType{ElemType: types.StringType}
	case objectListField:
		return types.ListType{ElemType: f.objectType()}
	default:
		return types.StringType
	}
}

func (f field) objectType() types.ObjectType {
	attrTypes := map[string]attr.Type{}
	for _, sub := range f.fields {
		attrTypes[sub.name] = sub.attrType()
	}
	return types.ObjectType{AttrTypes: attrTypes}
}

func (f field) schemaAttribute() schema.Attribute {
	required := f.required
	optional := !f.required && !f.computed
	computed := !f.required && !f.writeOnly

	switch f.typ {
	case boolField:
		var modifiers []planmodifier.Bool
		if computed {
			modifiers = append(modifiers, boolplanmodifier.UseStateForUnknown())
		}
		if f.forceNew {
			modifiers = append(modifiers, boolplanmodifier.RequiresReplace())
		}
		return schema.BoolAttribute{MarkdownDescription: f.description, Required: required, Optional: optional, Computed: computed, Sensitive: f.sensitive, PlanModifiers: modifiers}
	case intField:
		var modifiers []planmodifier.Int64
		if computed {
			modifiers = append(modifiers, int64planmodifier.UseStateForUnknown())
		}
		if f.forceNew {
			modifiers = append(modifiers, int64planmodifier.RequiresReplace())
		}
		return schema.Int64Attribute{MarkdownDescription: f.description, Required: required, Optional: optional, Computed: computed, Sensitive: f.sensitive, PlanModifiers: modifiers}
	case floatField:
		var modifiers []planmodifier.Float64
		if computed {
			modifiers = append(modifiers, float64planmodifier.UseStateForUnknown())
		}
		if f.forceNew {
			modifiers = append(modifiers, float64planmodifier.RequiresReplace())
		}
		return schema.Float64Attribute{MarkdownDescription: f.description, Required: required, Optional: optional, Computed: computed, Sensitive: f.sensitive, PlanModifiers: modifiers}
	case stringListField:
		var modifiers []planmodifier.List
		if computed {
			modifiers = append(modifiers, listplanmodifier.UseStateForUnknown())
		}
		if f.forceNew {
			modifiers = append(modifiers, listplanmodifier.RequiresReplace())
		}
		return schema.ListAttribute{MarkdownDescription: f.description, ElementType: types.StringType, Required: required, Optional: optional, Computed: computed, Sensitive: f.sensitive, PlanModifiers: modifiers}
	case stringMapField:
		var modifiers []planmodifier.Map
		if computed {
			modifiers = append(modifiers, mapplanmodifier.UseStateForUnknown())
		}
		if f.forceNew {
			modifiers = append(modifiers, mapplanmodifier.RequiresReplace())
		}
		return schema.MapAttribute{MarkdownDescription: f.description, ElementType: types.StringType, Required: required, Optional: optional, Computed: computed, Sensitive: f.sensitive, PlanModifiers: modifiers}
	case objectListField:
		var modifiers []planmodifier.List
		if computed {
			modifiers = append(modifiers, listplanmodifier.UseNonNullStateForUnknown())
		}
		if f.preserveNested {
			modifiers = append(modifiers, keepNestedModifier{fields: f.fields})
		}
		modifiers = append(modifiers, f.listModifiers...)
		attributes := map[string]schema.Attribute{}
		for _, sub := range f.fields {
			attributes[sub.name] = sub.nestedAttribute(f.preserveNested)
		}
		return schema.ListNestedAttribute{
			MarkdownDescription: f.description,
			NestedObject:        schema.NestedAttributeObject{Attributes: attributes},
			Required:            required,
			Optional:            optional,
			Computed:            computed,
			PlanModifiers:       modifiers,
			Validators:          f.listValidators,
		}
	default:
		var modifiers []planmodifier.String
		if computed && f.fallback == "" {
			modifiers = append(modifiers, stringplanmodifier.UseStateForUnknown())
		}
		if f.forceNew {
			modifiers = append(modifiers, stringplanmodifier.RequiresReplace())
		}
		attribute := schema.StringAttribute{MarkdownDescription: f.description, Required: required, Optional: optional, Computed: computed, Sensitive: f.sensitive, PlanModifiers: modifiers}
		if f.fallback != "" {
			attribute.Default = stringdefault.StaticString(f.fallback)
		}
		return attribute
	}
}

func (f field) nestedAttribute(keepUnset bool) schema.Attribute {
	if f.required {
		return schema.StringAttribute{MarkdownDescription: f.description, Required: true}
	}

	if keepUnset {
		switch f.typ {
		case boolField:
			return schema.BoolAttribute{MarkdownDescription: f.description, Optional: true, Computed: true}
		case stringListField:
			return schema.ListAttribute{MarkdownDescription: f.description, ElementType: types.StringType, Optional: true, Computed: true}
		default:
			return schema.StringAttribute{MarkdownDescription: f.description, Optional: true, Computed: true}
		}
	}

	switch f.typ {
	case boolField:
		return schema.BoolAttribute{MarkdownDescription: f.description, Optional: true, Computed: true, Default: booldefault.StaticBool(false)}
	case stringListField:
		return schema.ListAttribute{MarkdownDescription: f.description, ElementType: types.StringType, Optional: true, Computed: true, Default: listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{}))}
	default:
		return schema.StringAttribute{MarkdownDescription: f.description, Optional: true, Computed: true, Default: stringdefault.StaticString("")}
	}
}

// keepNestedModifier copies unset nested attributes from the matching item in
// prior state, keyed by "name" rather than list index. This avoids copying
// attributes across different items when a list is reordered or shortened, and
// avoids copying null onto newly appended items.
type keepNestedModifier struct {
	fields []field
}

func (m keepNestedModifier) Description(_ context.Context) string {
	return "Preserves unset attributes of each item from prior state, matching items by name."
}

func (m keepNestedModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m keepNestedModifier) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if req.StateValue.IsNull() || req.StateValue.IsUnknown() {
		return
	}
	if req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}

	priorByName := map[string][]map[string]attr.Value{}
	for _, elem := range req.StateValue.Elements() {
		obj, ok := elem.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		attrs := obj.Attributes()
		name, ok := attrs["name"].(types.String)
		if !ok || name.IsNull() || name.IsUnknown() {
			continue
		}
		itemName := name.ValueString()
		priorByName[itemName] = append(priorByName[itemName], attrs)
	}
	if len(priorByName) == 0 {
		return
	}

	configElems := req.ConfigValue.Elements()
	planElems := req.PlanValue.Elements()
	if len(planElems) != len(configElems) {
		return
	}

	changed := false
	seen := map[string]int{}
	newElems := make([]attr.Value, len(planElems))
	for i, planElem := range planElems {
		newElems[i] = planElem

		planObj, ok := planElem.(types.Object)
		if !ok || planObj.IsNull() || planObj.IsUnknown() {
			continue
		}
		configObj, ok := configElems[i].(types.Object)
		if !ok || configObj.IsNull() || configObj.IsUnknown() {
			continue
		}

		planAttrs := planObj.Attributes()
		configAttrs := configObj.Attributes()
		name, ok := planAttrs["name"].(types.String)
		if !ok || name.IsNull() || name.IsUnknown() {
			continue
		}

		itemName := name.ValueString()
		priorList := priorByName[itemName]
		occ := seen[itemName]
		seen[itemName]++
		if occ >= len(priorList) {
			continue
		}
		priorAttrs := priorList[occ]

		updatedAttrs := make(map[string]attr.Value, len(planAttrs))
		for k, v := range planAttrs {
			updatedAttrs[k] = v
		}

		objChanged := false
		for _, sub := range m.fields {
			cfgVal := configAttrs[sub.name]
			planVal := updatedAttrs[sub.name]
			priorVal := priorAttrs[sub.name]
			if cfgVal != nil && cfgVal.IsNull() && planVal != nil && planVal.IsUnknown() && priorVal != nil && !priorVal.IsNull() && !priorVal.IsUnknown() {
				updatedAttrs[sub.name] = priorVal
				objChanged = true
			}
		}

		if objChanged {
			obj, diags := types.ObjectValue(planObj.AttributeTypes(ctx), updatedAttrs)
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			newElems[i] = obj
			changed = true
		}
	}

	if !changed {
		return
	}

	listVal, diags := types.ListValue(req.PlanValue.ElementType(ctx), newElems)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.PlanValue = listVal
}

// nonEmptyListValidator rejects an explicitly configured empty list. Casdoor
// fills default items when signinItems/signupItems is empty on create (and on
// update for signinItems), which would otherwise fail apply with an
// inconsistent result.
type nonEmptyListValidator struct{}

func (v nonEmptyListValidator) Description(_ context.Context) string {
	return "list must contain at least one element when configured"
}

func (v nonEmptyListValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v nonEmptyListValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if len(req.ConfigValue.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(
			req.Path,
			"Empty list is not allowed",
			fmt.Sprintf("%s cannot be empty because Casdoor fills default items when the list is empty. Omit %s to keep Casdoor's items, or include at least one item.", req.Path, req.Path),
		)
	}
}

// signinItemLabelCheck guards against Casdoor's extendApplicationWithSigninItems
// legacy migration, which copies label into customCss and clears label whenever
// label is non-empty and customCss is empty.
type signinItemLabelCheck struct{}

func (c signinItemLabelCheck) Description(_ context.Context) string {
	return "requires a non-empty custom_css when a signin_items entry sets label"
}

func (c signinItemLabelCheck) MarkdownDescription(ctx context.Context) string {
	return c.Description(ctx)
}

func (c signinItemLabelCheck) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for i, elem := range req.ConfigValue.Elements() {
		obj, ok := elem.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		attrs := obj.Attributes()
		label, ok := attrs["label"].(types.String)
		if !ok || label.IsNull() || label.IsUnknown() || label.ValueString() == "" {
			continue
		}
		css, ok := attrs["custom_css"].(types.String)
		if ok && !css.IsNull() && !css.IsUnknown() && css.ValueString() == "" {
			resp.Diagnostics.AddAttributeError(
				req.Path.AtListIndex(i).AtName("label"),
				"Invalid signin_items label without custom_css",
				"Casdoor moves label into custom_css whenever custom_css is empty. Set a non-empty custom_css when configuring label.",
			)
		}
	}
}

func (c signinItemLabelCheck) PlanModifyList(ctx context.Context, req planmodifier.ListRequest, resp *planmodifier.ListResponse) {
	if req.Plan.Raw.IsNull() || req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.PlanValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}

	configElems := req.ConfigValue.Elements()
	planElems := req.PlanValue.Elements()
	if len(planElems) != len(configElems) {
		return
	}

	// Detect replacement (name change) so prior-state checks from the replaced
	// application do not reject a config that will receive fresh defaults.
	replacing := false
	if !req.State.Raw.IsNull() {
		var stateName, cfgName types.String
		if !req.State.GetAttribute(ctx, path.Root("name"), &stateName).HasError() &&
			!req.Config.GetAttribute(ctx, path.Root("name"), &cfgName).HasError() {
			replacing = cfgName.IsUnknown() || !stateName.Equal(cfgName)
		}
	}

	hasKnownPriorList := !replacing && !req.State.Raw.IsNull() && !req.StateValue.IsNull() && !req.StateValue.IsUnknown()
	priorCounts := map[string]int{}
	if hasKnownPriorList {
		for _, elem := range req.StateValue.Elements() {
			obj, ok := elem.(types.Object)
			if !ok || obj.IsNull() || obj.IsUnknown() {
				continue
			}
			if name, ok := obj.Attributes()["name"].(types.String); ok && !name.IsNull() && !name.IsUnknown() {
				priorCounts[name.ValueString()]++
			}
		}
	}

	seen := map[string]int{}
	for i, planElem := range planElems {
		planObj, ok := planElem.(types.Object)
		if !ok || planObj.IsNull() || planObj.IsUnknown() {
			continue
		}
		configObj, ok := configElems[i].(types.Object)
		if !ok || configObj.IsNull() || configObj.IsUnknown() {
			continue
		}

		planAttrs := planObj.Attributes()
		configAttrs := configObj.Attributes()

		itemName := ""
		nameKnown := false
		occ := 0
		if name, ok := planAttrs["name"].(types.String); ok && !name.IsNull() && !name.IsUnknown() {
			itemName = name.ValueString()
			nameKnown = true
			occ = seen[itemName]
			seen[itemName]++
		}

		label, ok := planAttrs["label"].(types.String)
		if !ok || label.IsNull() || label.IsUnknown() || label.ValueString() == "" {
			continue
		}

		cfgCss, ok := configAttrs["custom_css"].(types.String)
		if !ok {
			continue
		}
		planCss, ok := planAttrs["custom_css"].(types.String)
		if !ok {
			continue
		}

		// Explicit empty custom_css always fails regardless of create/update/replace.
		if !cfgCss.IsNull() && !cfgCss.IsUnknown() && cfgCss.ValueString() == "" {
			resp.Diagnostics.AddAttributeError(
				req.Path.AtListIndex(i).AtName("label"),
				"Invalid signin_items label without custom_css",
				"Casdoor moves label into custom_css whenever custom_css is empty. Set a non-empty custom_css when configuring label.",
			)
			continue
		}

		// If custom_css is configured to a non-empty or dynamic unknown value, allow it.
		if !cfgCss.IsNull() {
			continue
		}

		isCustomAttr, _ := planAttrs["is_custom"].(types.Bool)
		isCustom := !isCustomAttr.IsNull() && !isCustomAttr.IsUnknown() && isCustomAttr.ValueBool()

		if hasKnownPriorList {
			if !planCss.IsNull() && !planCss.IsUnknown() && planCss.ValueString() == "" {
				resp.Diagnostics.AddAttributeError(
					req.Path.AtListIndex(i).AtName("label"),
					"Invalid signin_items label without custom_css",
					"This item currently has an empty custom_css, and Casdoor moves label into custom_css whenever custom_css is empty. Set a non-empty custom_css when configuring label.",
				)
				continue
			}
			if planCss.IsUnknown() && (isCustom || (nameKnown && occ >= priorCounts[itemName])) {
				resp.Diagnostics.AddAttributeError(
					req.Path.AtListIndex(i).AtName("label"),
					"Invalid signin_items label without custom_css",
					"New sign-in items have an empty custom_css by default, and Casdoor moves label into custom_css whenever custom_css is empty. Set a non-empty custom_css when configuring label.",
				)
			}
		} else if (req.State.Raw.IsNull() || replacing) && isCustom {
			resp.Diagnostics.AddAttributeError(
				req.Path.AtListIndex(i).AtName("label"),
				"Invalid signin_items label without custom_css",
				"Custom sign-in items have an empty custom_css by default, and Casdoor moves label into custom_css whenever custom_css is empty. Set a non-empty custom_css when configuring label.",
			)
		}
	}
}

func (f field) toValue(raw any) (attr.Value, diag.Diagnostics) {
	var diags diag.Diagnostics

	switch f.typ {
	case boolField:
		b, _ := raw.(bool)
		return types.BoolValue(b), diags
	case intField:
		n, err := toNumber(raw).Int64()
		if err != nil {
			f64, _ := toNumber(raw).Float64()
			n = int64(f64)
		}
		return types.Int64Value(n), diags
	case floatField:
		f64, _ := toNumber(raw).Float64()
		return types.Float64Value(f64), diags
	case stringListField:
		items, _ := raw.([]any)
		elems := []attr.Value{}
		for _, item := range items {
			elems = append(elems, types.StringValue(toString(item)))
		}
		return types.ListValue(types.StringType, elems)
	case stringMapField:
		items, _ := raw.(map[string]any)
		elems := map[string]attr.Value{}
		for k, v := range items {
			elems[k] = types.StringValue(toString(v))
		}
		return types.MapValue(types.StringType, elems)
	case objectListField:
		items, _ := raw.([]any)
		elems := []attr.Value{}
		for _, item := range items {
			m, _ := item.(map[string]any)
			attrs := map[string]attr.Value{}
			for _, sub := range f.fields {
				value, d := sub.toValue(m[sub.key])
				diags.Append(d...)
				attrs[sub.name] = value
			}
			obj, d := types.ObjectValue(f.objectType().AttrTypes, attrs)
			diags.Append(d...)
			elems = append(elems, obj)
		}
		list, d := types.ListValue(f.objectType(), elems)
		diags.Append(d...)
		return list, diags
	default:
		return types.StringValue(toString(raw)), diags
	}
}

func (f field) fromValue(value attr.Value, existing any) any {
	switch f.typ {
	case boolField:
		return value.(types.Bool).ValueBool()
	case intField:
		return value.(types.Int64).ValueInt64()
	case floatField:
		return value.(types.Float64).ValueFloat64()
	case stringListField:
		res := []string{}
		for _, elem := range value.(types.List).Elements() {
			res = append(res, elem.(types.String).ValueString())
		}
		return res
	case stringMapField:
		res := map[string]string{}
		for k, elem := range value.(types.Map).Elements() {
			res[k] = elem.(types.String).ValueString()
		}
		return res
	case objectListField:
		old := map[string][]map[string]any{}
		items, _ := existing.([]any)
		for _, item := range items {
			if m, ok := item.(map[string]any); ok {
				name := toString(m["name"])
				old[name] = append(old[name], m)
			}
		}

		seen := map[string]int{}
		res := []map[string]any{}
		for _, elem := range value.(types.List).Elements() {
			obj, ok := elem.(types.Object)
			if !ok || obj.IsNull() || obj.IsUnknown() {
				continue
			}
			attrs := obj.Attributes()
			nameAttr, _ := attrs["name"].(types.String)
			name := nameAttr.ValueString()
			occ := seen[name]
			seen[name]++
			m := map[string]any{}
			if occ < len(old[name]) {
				for k, v := range old[name][occ] {
					m[k] = v
				}
			}
			for _, sub := range f.fields {
				subVal := attrs[sub.name]
				if subVal == nil || (f.preserveNested && (subVal.IsNull() || subVal.IsUnknown())) {
					continue
				}
				m[sub.key] = sub.fromValue(subVal, m[sub.key])
			}
			res = append(res, m)
		}
		return res
	default:
		return value.(types.String).ValueString()
	}
}

func (f field) nullValue() attr.Value {
	switch f.typ {
	case boolField:
		return types.BoolNull()
	case intField:
		return types.Int64Null()
	case floatField:
		return types.Float64Null()
	case stringListField:
		return types.ListNull(types.StringType)
	case stringMapField:
		return types.MapNull(types.StringType)
	case objectListField:
		return types.ListNull(f.objectType())
	default:
		return types.StringNull()
	}
}

func hasUnknownNestedAttr(value attr.Value) bool {
	list, ok := value.(types.List)
	if !ok || list.IsNull() || list.IsUnknown() {
		return false
	}
	for _, elem := range list.Elements() {
		obj, ok := elem.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		for _, attrVal := range obj.Attributes() {
			if attrVal != nil && attrVal.IsUnknown() {
				return true
			}
		}
	}
	return false
}

func toNumber(raw any) json.Number {
	switch v := raw.(type) {
	case json.Number:
		return v
	case nil:
		return "0"
	default:
		return json.Number(fmt.Sprint(v))
	}
}

func toString(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}
