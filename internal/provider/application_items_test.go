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
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func applicationField(t *testing.T, name string) field {
	t.Helper()

	for _, kind := range objectKinds {
		if kind.name != "application" {
			continue
		}
		for _, f := range kind.fields {
			if f.name == name {
				return f
			}
		}
	}

	t.Fatalf("application field %q not found", name)

	return field{}
}

func TestApplicationFormItemsSchema(t *testing.T) {
	tests := []struct {
		fieldName string
		key       string
		nested    map[string]bool // attribute name -> required
	}{
		{
			fieldName: "signin_items",
			key:       "signinItems",
			nested: map[string]bool{
				"name":        true,
				"visible":     false,
				"is_custom":   false,
				"label":       false,
				"placeholder": false,
				"rule":        false,
				"custom_css":  false,
			},
		},
		{
			fieldName: "signup_items",
			key:       "signupItems",
			nested: map[string]bool{
				"name":        true,
				"visible":     false,
				"required":    false,
				"prompted":    false,
				"type":        false,
				"rule":        false,
				"label":       false,
				"placeholder": false,
				"regex":       false,
				"custom_css":  false,
				"options":     false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.fieldName, func(t *testing.T) {
			f := applicationField(t, tt.fieldName)
			if f.key != tt.key {
				t.Fatalf("key = %q, want %q", f.key, tt.key)
			}
			if f.typ != objectListField {
				t.Fatalf("type = %v, want objectListField", f.typ)
			}
			if !f.preserveNested {
				t.Fatal("field must keep unset nested attributes")
			}

			attr, ok := f.schemaAttribute().(schema.ListNestedAttribute)
			if !ok {
				t.Fatalf("schema attribute = %T, want schema.ListNestedAttribute", f.schemaAttribute())
			}
			if attr.Required || !attr.Optional || !attr.Computed {
				t.Fatalf("list must be Optional+Computed, got required=%v optional=%v computed=%v", attr.Required, attr.Optional, attr.Computed)
			}
			if len(attr.NestedObject.Attributes) != len(tt.nested) {
				t.Fatalf("nested attributes = %d, want %d", len(attr.NestedObject.Attributes), len(tt.nested))
			}

			for name, required := range tt.nested {
				sub, ok := attr.NestedObject.Attributes[name]
				if !ok {
					t.Fatalf("nested attribute %q not found", name)
				}
				if required {
					if !sub.IsRequired() {
						t.Fatalf("%q must be required", name)
					}
					continue
				}
				if !sub.IsOptional() || !sub.IsComputed() {
					t.Fatalf("%q must be Optional+Computed, got required=%v optional=%v computed=%v", name, sub.IsRequired(), sub.IsOptional(), sub.IsComputed())
				}
				switch a := sub.(type) {
				case schema.BoolAttribute:
					if a.Default != nil {
						t.Fatalf("%q must not have a default", name)
					}
				case schema.StringAttribute:
					if a.Default != nil {
						t.Fatalf("%q must not have a default", name)
					}
				case schema.ListAttribute:
					if a.Default != nil {
						t.Fatalf("%q must not have a default", name)
					}
				default:
					t.Fatalf("%q has unexpected schema type %T", name, sub)
				}
			}

			if tt.fieldName == "signup_items" {
				options, ok := attr.NestedObject.Attributes["options"].(schema.ListAttribute)
				if !ok {
					t.Fatalf("options = %T, want schema.ListAttribute", attr.NestedObject.Attributes["options"])
				}
				if !options.ElementType.Equal(types.StringType) {
					t.Fatalf("options element type = %v, want %v", options.ElementType, types.StringType)
				}
			}
		})
	}
}

func TestSignupItemsRoundTripKeepsUnsetFields(t *testing.T) {
	f := applicationField(t, "signup_items")

	raw := []any{
		map[string]any{
			"name":        "Email",
			"visible":     true,
			"required":    true,
			"prompted":    false,
			"type":        "",
			"customCss":   ".email-field {}",
			"label":       "Work email",
			"placeholder": "you@example.com",
			"options":     nil,
			"regex":       "",
			"rule":        "None",
			"customField": "kept",
		},
	}

	value, diags := f.toValue(raw)
	if diags.HasError() {
		t.Fatalf("toValue diagnostics: %v", diags)
	}
	attrs := value.(types.List).Elements()[0].(types.Object).Attributes()
	if got := attrs["custom_css"].(types.String).ValueString(); got != ".email-field {}" {
		t.Fatalf("custom_css = %q", got)
	}
	if got := attrs["label"].(types.String).ValueString(); got != "Work email" {
		t.Fatalf("label = %q", got)
	}
	if !attrs["options"].(types.List).IsNull() && len(attrs["options"].(types.List).Elements()) != 0 {
		t.Fatalf("options = %v, want empty", attrs["options"])
	}

	objectType := f.objectType()
	plan := types.ListValueMust(objectType, []attr.Value{
		types.ObjectValueMust(objectType.AttrTypes, map[string]attr.Value{
			"name":        types.StringValue("Email"),
			"visible":     types.BoolValue(false),
			"required":    types.BoolNull(),
			"prompted":    types.BoolUnknown(),
			"type":        types.StringNull(),
			"rule":        types.StringNull(),
			"label":       types.StringUnknown(),
			"placeholder": types.StringNull(),
			"regex":       types.StringNull(),
			"custom_css":  types.StringUnknown(),
			"options":     types.ListNull(types.StringType),
		}),
	})

	updated := f.fromValue(plan, raw)
	items := updated.([]map[string]any)
	if len(items) != 1 {
		t.Fatalf("updated items = %d, want 1", len(items))
	}
	item := items[0]
	if got := item["visible"]; got != false {
		t.Fatalf("visible = %v, want false", got)
	}
	for key, want := range map[string]any{
		"name":        "Email",
		"required":    true,
		"prompted":    false,
		"customCss":   ".email-field {}",
		"label":       "Work email",
		"placeholder": "you@example.com",
		"regex":       "",
		"rule":        "None",
		"customField": "kept",
	} {
		if got := item[key]; got != want {
			t.Fatalf("%s = %#v, want %#v", key, got, want)
		}
	}
	if got, ok := item["options"]; !ok || got != nil {
		// The old options value was JSON null; it must not be replaced with a list.
		t.Fatalf("options = %#v (present=%v), want preserved nil", got, ok)
	}
}

func TestSigninItemsRoundTripKeepsUnsetFields(t *testing.T) {
	f := applicationField(t, "signin_items")

	raw := []any{
		map[string]any{
			"name":        "Forgot password?",
			"visible":     true,
			"isCustom":    false,
			"label":       "",
			"placeholder": "",
			"rule":        "None",
			"customCss":   ".login-forget-password {}",
			"customField": "kept",
		},
	}

	value, diags := f.toValue(raw)
	if diags.HasError() {
		t.Fatalf("toValue diagnostics: %v", diags)
	}
	attrs := value.(types.List).Elements()[0].(types.Object).Attributes()
	if attrs["is_custom"].(types.Bool).IsNull() {
		t.Fatal("is_custom must be read from isCustom")
	}
	if got := attrs["custom_css"].(types.String).ValueString(); got != ".login-forget-password {}" {
		t.Fatalf("custom_css = %q", got)
	}

	objectType := f.objectType()
	plan := types.ListValueMust(objectType, []attr.Value{
		types.ObjectValueMust(objectType.AttrTypes, map[string]attr.Value{
			"name":        types.StringValue("Forgot password?"),
			"visible":     types.BoolValue(false),
			"is_custom":   types.BoolNull(),
			"label":       types.StringNull(),
			"placeholder": types.StringNull(),
			"rule":        types.StringNull(),
			"custom_css":  types.StringNull(),
		}),
	})

	updated := f.fromValue(plan, raw)
	items := updated.([]map[string]any)
	if len(items) != 1 {
		t.Fatalf("updated items = %d, want 1", len(items))
	}
	item := items[0]
	if got := item["visible"]; got != false {
		t.Fatalf("visible = %v, want false", got)
	}
	for key, want := range map[string]any{
		"name":        "Forgot password?",
		"isCustom":    false,
		"rule":        "None",
		"customCss":   ".login-forget-password {}",
		"customField": "kept",
	} {
		if got := item[key]; got != want {
			t.Fatalf("%s = %#v, want %#v", key, got, want)
		}
	}
}
