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
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func resourceField(t *testing.T, kindName, fieldName string) field {
	t.Helper()

	for _, kind := range objectKinds {
		if kind.name != kindName {
			continue
		}
		for _, f := range kind.fields {
			if f.name == fieldName {
				return f
			}
		}
	}

	t.Fatalf("%s field %q not found", kindName, fieldName)

	return field{}
}

func applicationField(t *testing.T, name string) field {
	t.Helper()
	return resourceField(t, "application", name)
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

			listAttr, ok := f.schemaAttribute().(schema.ListNestedAttribute)
			if !ok {
				t.Fatalf("schema attribute = %T, want schema.ListNestedAttribute", f.schemaAttribute())
			}
			if listAttr.Required || !listAttr.Optional || !listAttr.Computed {
				t.Fatalf("list must be Optional+Computed, got required=%v optional=%v computed=%v", listAttr.Required, listAttr.Optional, listAttr.Computed)
			}
			hasKeepNested := false
			hasSigninLabelMod := false
			for _, pm := range listAttr.PlanModifiers {
				if _, ok := pm.(keepNestedModifier); ok {
					hasKeepNested = true
				}
				if _, ok := pm.(signinItemLabelCheck); ok {
					hasSigninLabelMod = true
				}
			}
			if !hasKeepNested {
				t.Fatal("list must include name-keyed keepNestedModifier")
			}
			if tt.fieldName == "signin_items" && !hasSigninLabelMod {
				t.Fatal("signin_items must include signinItemLabelCheck plan modifier")
			}

			hasNonEmptyVal := false
			hasSigninLabelVal := false
			for _, v := range listAttr.Validators {
				if _, ok := v.(nonEmptyListValidator); ok {
					hasNonEmptyVal = true
				}
				if _, ok := v.(signinItemLabelCheck); ok {
					hasSigninLabelVal = true
				}
			}
			if !hasNonEmptyVal {
				t.Fatal("list must include nonEmptyListValidator")
			}
			if tt.fieldName == "signin_items" && !hasSigninLabelVal {
				t.Fatal("signin_items must include signinItemLabelCheck validator")
			}
			if len(listAttr.NestedObject.Attributes) != len(tt.nested) {
				t.Fatalf("nested attributes = %d, want %d", len(listAttr.NestedObject.Attributes), len(tt.nested))
			}

			for name, required := range tt.nested {
				sub, ok := listAttr.NestedObject.Attributes[name]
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
					if len(a.PlanModifiers) != 0 {
						t.Fatalf("%q must not use index-based plan modifiers, got %d", name, len(a.PlanModifiers))
					}
				case schema.StringAttribute:
					if a.Default != nil {
						t.Fatalf("%q must not have a default", name)
					}
					if len(a.PlanModifiers) != 0 {
						t.Fatalf("%q must not use index-based plan modifiers, got %d", name, len(a.PlanModifiers))
					}
				case schema.ListAttribute:
					if a.Default != nil {
						t.Fatalf("%q must not have a default", name)
					}
					if len(a.PlanModifiers) != 0 {
						t.Fatalf("%q must not use index-based plan modifiers, got %d", name, len(a.PlanModifiers))
					}
				default:
					t.Fatalf("%q has unexpected schema type %T", name, sub)
				}
			}

			if tt.fieldName == "signup_items" {
				options, ok := listAttr.NestedObject.Attributes["options"].(schema.ListAttribute)
				if !ok {
					t.Fatalf("options = %T, want schema.ListAttribute", listAttr.NestedObject.Attributes["options"])
				}
				if !options.ElementType.Equal(types.StringType) {
					t.Fatalf("options element type = %v, want %v", options.ElementType, types.StringType)
				}
			}
		})
	}
}

func TestSyncerTableColumnsValuesSchemaHasDefault(t *testing.T) {
	f := resourceField(t, "syncer", "table_columns")
	listAttr, ok := f.schemaAttribute().(schema.ListNestedAttribute)
	if !ok {
		t.Fatalf("schema attribute = %T, want schema.ListNestedAttribute", f.schemaAttribute())
	}
	valuesAttr, ok := listAttr.NestedObject.Attributes["values"].(schema.ListAttribute)
	if !ok {
		t.Fatalf("values = %T, want schema.ListAttribute", listAttr.NestedObject.Attributes["values"])
	}
	if !valuesAttr.ElementType.Equal(types.StringType) {
		t.Fatalf("values element type = %v, want %v", valuesAttr.ElementType, types.StringType)
	}
	if valuesAttr.Default == nil {
		t.Fatal("non-preserveNested stringList nested attribute must have an empty-list default to avoid perpetual unknown plan churn")
	}
}

func TestSignupItemsRoundTripKeepsUnsetFields(t *testing.T) {
	f := applicationField(t, "signup_items")

	raw := []any{
		map[string]any{
			"name":        "Email",
			"visible":     true,
			"required":    true,
			"prompted":    true,
			"type":        "Input",
			"customCss":   ".email-field {}",
			"label":       "Work email",
			"placeholder": "you@example.com",
			"options":     nil,
			"regex":       "^.+@.+$",
			"rule":        "None",
			"customField": "kept",
		},
	}

	value, diags := f.toValue(raw)
	if diags.HasError() {
		t.Fatalf("toValue diagnostics: %v", diags)
	}
	attrs := value.(types.List).Elements()[0].(types.Object).Attributes()
	if !attrs["prompted"].(types.Bool).ValueBool() {
		t.Fatal("prompted = false, want true")
	}
	if got := attrs["type"].(types.String).ValueString(); got != "Input" {
		t.Fatalf("type = %q, want Input", got)
	}
	if got := attrs["custom_css"].(types.String).ValueString(); got != ".email-field {}" {
		t.Fatalf("custom_css = %q", got)
	}
	if got := attrs["label"].(types.String).ValueString(); got != "Work email" {
		t.Fatalf("label = %q", got)
	}
	if got := attrs["regex"].(types.String).ValueString(); got != "^.+@.+$" {
		t.Fatalf("regex = %q, want ^.+@.+$", got)
	}
	if attrs["options"].(types.List).IsNull() || len(attrs["options"].(types.List).Elements()) != 0 {
		t.Fatalf("options = %v, want non-null empty list", attrs["options"])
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
		"prompted":    true,
		"type":        "Input",
		"customCss":   ".email-field {}",
		"label":       "Work email",
		"placeholder": "you@example.com",
		"regex":       "^.+@.+$",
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
			"isCustom":    true,
			"label":       "Reset",
			"placeholder": "Enter email",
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
	if !attrs["is_custom"].(types.Bool).ValueBool() {
		t.Fatal("is_custom = false, want true (must read from isCustom)")
	}
	if got := attrs["label"].(types.String).ValueString(); got != "Reset" {
		t.Fatalf("label = %q, want Reset", got)
	}
	if got := attrs["placeholder"].(types.String).ValueString(); got != "Enter email" {
		t.Fatalf("placeholder = %q, want Enter email", got)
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
		"isCustom":    true,
		"label":       "Reset",
		"placeholder": "Enter email",
		"rule":        "None",
		"customCss":   ".login-forget-password {}",
		"customField": "kept",
	} {
		if got := item[key]; got != want {
			t.Fatalf("%s = %#v, want %#v", key, got, want)
		}
	}
}

func TestFromValueSkipsNullAndUnknownObjectElements(t *testing.T) {
	f := applicationField(t, "signin_items")
	objectType := f.objectType()
	list := types.ListValueMust(objectType, []attr.Value{
		types.ObjectNull(objectType.AttrTypes),
		types.ObjectUnknown(objectType.AttrTypes),
		types.ObjectValueMust(objectType.AttrTypes, map[string]attr.Value{
			"name":        types.StringValue("Logo"),
			"visible":     types.BoolValue(true),
			"is_custom":   types.BoolNull(),
			"label":       types.StringNull(),
			"placeholder": types.StringNull(),
			"rule":        types.StringNull(),
			"custom_css":  types.StringNull(),
		}),
	})

	items := f.fromValue(list, nil).([]map[string]any)
	if len(items) != 1 || items[0]["name"] != "Logo" {
		t.Fatalf("items = %#v, want single Logo item", items)
	}
}

// fakeCasdoorServer simulates Casdoor's object CRUD API for protocol-level tests.
type fakeCasdoorServer struct {
	mu          sync.Mutex
	objects     map[string]map[string]any
	updateCalls int
	failUpdate  bool
	server      *httptest.Server
}

func newFakeCasdoorServer(t *testing.T) *fakeCasdoorServer {
	t.Helper()
	fc := &fakeCasdoorServer{objects: map[string]map[string]any{}}
	fc.server = httptest.NewServer(http.HandlerFunc(fc.handle))
	t.Cleanup(fc.server.Close)
	return fc
}

func (fc *fakeCasdoorServer) handle(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	w.Header().Set("Content-Type", "application/json")

	fc.mu.Lock()
	defer fc.mu.Unlock()

	switch r.URL.Path {
	case "/api/get-application", "/api/get-syncer":
		obj := fc.objects[id]
		if obj == nil {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": nil})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": cloneMap(obj)})

	case "/api/add-application":
		var obj map[string]any
		if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if list, ok := obj["signinItems"].([]any); !ok || len(list) == 0 {
			obj["signinItems"] = defaultFakeSigninItems()
		}
		if list, ok := obj["signupItems"].([]any); !ok || len(list) == 0 {
			obj["signupItems"] = defaultFakeSignupItems()
		}
		normalizeFakeApp(obj)
		fc.objects[id] = obj
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": "Affected"})

	case "/api/update-application":
		fc.updateCalls++
		if fc.failUpdate {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "error", "msg": "injected update error"})
			return
		}
		var obj map[string]any
		if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if list, ok := obj["signinItems"].([]any); !ok || len(list) == 0 {
			obj["signinItems"] = defaultFakeSigninItems()
		}
		normalizeFakeApp(obj)
		fc.objects[id] = obj
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": "Affected"})

	case "/api/add-syncer", "/api/update-syncer":
		var obj map[string]any
		if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fc.objects[id] = obj
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": "Affected"})

	case "/api/delete-application", "/api/delete-syncer":
		delete(fc.objects, id)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": "Affected"})

	default:
		http.NotFound(w, r)
	}
}

func (fc *fakeCasdoorServer) get(id string) map[string]any {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return cloneMap(fc.objects[id])
}

func (fc *fakeCasdoorServer) getUpdateCalls() int {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	return fc.updateCalls
}

func (fc *fakeCasdoorServer) setFailUpdate(fail bool) {
	fc.mu.Lock()
	defer fc.mu.Unlock()
	fc.failUpdate = fail
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	b, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func defaultFakeSigninItems() []any {
	return []any{
		map[string]any{"name": "Back button", "visible": true, "isCustom": false, "label": "", "placeholder": "", "rule": "None", "customCss": ".back-button {}"},
		map[string]any{"name": "Languages", "visible": true, "isCustom": false, "label": "", "placeholder": "", "rule": "None", "customCss": ".login-languages {}"},
		map[string]any{"name": "Logo", "visible": true, "isCustom": false, "label": "", "placeholder": "", "rule": "None", "customCss": ".login-logo-box {}"},
		map[string]any{"name": "Forgot password?", "visible": true, "isCustom": false, "label": "", "placeholder": "", "rule": "None", "customCss": ".login-forget-password {}"},
	}
}

func defaultFakeSignupItems() []any {
	return []any{
		map[string]any{"name": "ID", "visible": false, "required": true, "prompted": false, "type": "", "customCss": "", "label": "", "placeholder": "", "options": nil, "regex": "", "rule": "Random"},
		map[string]any{"name": "Logo", "visible": true, "required": false, "prompted": false, "type": "", "customCss": ".signup-logo {}", "label": "", "placeholder": "", "options": nil, "regex": "", "rule": "None"},
		map[string]any{"name": "Username", "visible": true, "required": true, "prompted": false, "type": "", "customCss": ".signup-username {}", "label": "User", "placeholder": "Enter username", "options": nil, "regex": "", "rule": "None"},
		map[string]any{"name": "Email", "visible": true, "required": true, "prompted": false, "type": "", "customCss": ".signup-email {}", "label": "Work email", "placeholder": "you@example.com", "options": []any{"opt1", "opt2"}, "regex": "^.+@.+$", "rule": "No verification"},
	}
}

// normalizeFakeApp fills Go zero-value defaults for omitted struct fields, matching Casdoor's JSON unmarshaling.
func normalizeFakeApp(obj map[string]any) {
	if items, ok := obj["signinItems"].([]any); ok {
		for _, raw := range items {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range []string{"label", "placeholder", "rule", "customCss"} {
				if _, exists := m[k]; !exists {
					m[k] = ""
				}
			}
			for _, k := range []string{"visible", "isCustom"} {
				if _, exists := m[k]; !exists {
					m[k] = false
				}
			}
			// Mirror Casdoor's extendApplicationWithSigninItems label->customCss migration.
			if label, _ := m["label"].(string); label != "" {
				if css, _ := m["customCss"].(string); css == "" {
					m["customCss"] = label
					m["label"] = ""
				}
			}
		}
	}
	if items, ok := obj["signupItems"].([]any); ok {
		for _, raw := range items {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range []string{"type", "customCss", "label", "placeholder", "regex", "rule"} {
				if _, exists := m[k]; !exists {
					m[k] = ""
				}
			}
			for _, k := range []string{"visible", "required", "prompted"} {
				if _, exists := m[k]; !exists {
					m[k] = false
				}
			}
			if _, exists := m["options"]; !exists {
				m["options"] = nil
			}
		}
	}
}

type proto6Harness struct {
	t      *testing.T
	server tfprotov6.ProviderServer
	cas    *fakeCasdoorServer
}

func newProto6Harness(t *testing.T) *proto6Harness {
	t.Helper()
	ctx := context.Background()
	cas := newFakeCasdoorServer(t)
	srv := providerserver.NewProtocol6(New("test")())()

	cfgType := tftypes.Object{
		AttributeTypes: map[string]tftypes.Type{
			"endpoint":      tftypes.String,
			"client_id":     tftypes.String,
			"client_secret": tftypes.String,
		},
	}
	cfgVal := tftypes.NewValue(cfgType, map[string]tftypes.Value{
		"endpoint":      tftypes.NewValue(tftypes.String, cas.server.URL),
		"client_id":     tftypes.NewValue(tftypes.String, "cid"),
		"client_secret": tftypes.NewValue(tftypes.String, "csec"),
	})
	dv := mustDynamicValue(t, cfgType, cfgVal)
	resp, err := srv.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{Config: &dv})
	if err != nil {
		t.Fatalf("ConfigureProvider err: %v", err)
	}
	assertNoProtoDiags(t, resp.Diagnostics)
	return &proto6Harness{t: t, server: srv, cas: cas}
}

func mustDynamicValue(t *testing.T, typ tftypes.Type, val tftypes.Value) tfprotov6.DynamicValue {
	t.Helper()
	dv, err := tfprotov6.NewDynamicValue(typ, val)
	if err != nil {
		t.Fatalf("NewDynamicValue: %v", err)
	}
	return dv
}

func (h *proto6Harness) resourceType(kindName string) tftypes.Object {
	h.t.Helper()
	for _, kind := range objectKinds {
		if kind.name == kindName {
			r := &objectResource{kind: kind}
			var sresp resource.SchemaResponse
			r.Schema(context.Background(), resource.SchemaRequest{}, &sresp)
			return sresp.Schema.Type().TerraformType(context.Background()).(tftypes.Object)
		}
	}
	h.t.Fatalf("kind %q not found", kindName)
	return tftypes.Object{}
}

func (h *proto6Harness) buildConfig(resType tftypes.Object, overrides map[string]tftypes.Value) tftypes.Value {
	return nestedObjectVal(resType, overrides)
}

// proposeNewState mirrors Terraform Core's index-based ProposedNewObject merge
// (taking configured non-null values and copying prior state for null attributes).
func proposeNewState(typ tftypes.Type, prior, cfg tftypes.Value) tftypes.Value {
	if prior.IsNull() || !prior.IsKnown() {
		return cfg
	}
	if cfg.IsNull() {
		return prior
	}
	if !cfg.IsKnown() {
		return cfg
	}
	switch t := typ.(type) {
	case tftypes.Object:
		var pMap, cMap map[string]tftypes.Value
		_ = prior.As(&pMap)
		_ = cfg.As(&cMap)
		out := map[string]tftypes.Value{}
		for k, attrTyp := range t.AttributeTypes {
			out[k] = proposeNewState(attrTyp, pMap[k], cMap[k])
		}
		return tftypes.NewValue(t, out)
	case tftypes.List:
		var pElems, cElems []tftypes.Value
		_ = prior.As(&pElems)
		_ = cfg.As(&cElems)
		out := make([]tftypes.Value, len(cElems))
		for i, ce := range cElems {
			if i < len(pElems) {
				out[i] = proposeNewState(t.ElementType, pElems[i], ce)
			} else {
				out[i] = ce
			}
		}
		return tftypes.NewValue(t, out)
	default:
		return cfg
	}
}

func (h *proto6Harness) validate(typeName string, resType tftypes.Object, cfg tftypes.Value) []*tfprotov6.Diagnostic {
	h.t.Helper()
	cfgDV := mustDynamicValue(h.t, resType, cfg)
	resp, err := h.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: typeName,
		Config:   &cfgDV,
	})
	if err != nil {
		h.t.Fatalf("ValidateResourceConfig err: %v", err)
	}
	return resp.Diagnostics
}

func (h *proto6Harness) planChangeRaw(typeName string, resType tftypes.Object, prior, cfg tftypes.Value) *tfprotov6.PlanResourceChangeResponse {
	h.t.Helper()
	ctx := context.Background()
	proposed := proposeNewState(resType, prior, cfg)

	priorDV := mustDynamicValue(h.t, resType, prior)
	cfgDV := mustDynamicValue(h.t, resType, cfg)
	propDV := mustDynamicValue(h.t, resType, proposed)

	resp, err := h.server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName:         typeName,
		PriorState:       &priorDV,
		ProposedNewState: &propDV,
		Config:           &cfgDV,
	})
	if err != nil {
		h.t.Fatalf("PlanResourceChange err: %v", err)
	}
	return resp
}

func (h *proto6Harness) planChange(typeName string, resType tftypes.Object, prior, cfg tftypes.Value) (tftypes.Value, *tfprotov6.PlanResourceChangeResponse) {
	h.t.Helper()
	resp := h.planChangeRaw(typeName, resType, prior, cfg)
	assertNoProtoDiags(h.t, resp.Diagnostics)

	planned, err := resp.PlannedState.Unmarshal(resType)
	if err != nil {
		h.t.Fatalf("Unmarshal planned state: %v", err)
	}
	return planned, resp
}

func (h *proto6Harness) importAndRead(typeName string, resType tftypes.Object, importID string) tftypes.Value {
	h.t.Helper()
	ctx := context.Background()
	impResp, err := h.server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{
		TypeName: typeName,
		ID:       importID,
	})
	if err != nil {
		h.t.Fatalf("ImportResourceState err: %v", err)
	}
	assertNoProtoDiags(h.t, impResp.Diagnostics)
	if len(impResp.ImportedResources) != 1 {
		h.t.Fatalf("ImportedResources = %d, want 1", len(impResp.ImportedResources))
	}

	readResp, err := h.server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{
		TypeName:     typeName,
		CurrentState: impResp.ImportedResources[0].State,
	})
	if err != nil {
		h.t.Fatalf("ReadResource err: %v", err)
	}
	assertNoProtoDiags(h.t, readResp.Diagnostics)

	readState, err := readResp.NewState.Unmarshal(resType)
	if err != nil {
		h.t.Fatalf("Unmarshal ReadResource state: %v", err)
	}
	return readState
}

func assertHasProtoError(t *testing.T, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			return
		}
	}
	t.Fatalf("expected error diagnostic, got %v", diags)
}

func (h *proto6Harness) plan(typeName string, resType tftypes.Object, prior, cfg tftypes.Value) tftypes.Value {
	h.t.Helper()
	planned, _ := h.planChange(typeName, resType, prior, cfg)
	return planned
}

func (h *proto6Harness) apply(typeName string, resType tftypes.Object, prior, planned, cfg tftypes.Value) tftypes.Value {
	h.t.Helper()
	ctx := context.Background()

	priorDV := mustDynamicValue(h.t, resType, prior)
	plannedDV := mustDynamicValue(h.t, resType, planned)
	cfgDV := mustDynamicValue(h.t, resType, cfg)

	resp, err := h.server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     typeName,
		PriorState:   &priorDV,
		PlannedState: &plannedDV,
		Config:       &cfgDV,
	})
	if err != nil {
		h.t.Fatalf("ApplyResourceChange err: %v", err)
	}
	assertNoProtoDiags(h.t, resp.Diagnostics)

	newState, err := resp.NewState.Unmarshal(resType)
	if err != nil {
		h.t.Fatalf("Unmarshal new state: %v", err)
	}
	// Verify Terraform Core's plan-to-apply consistency contract: every known
	// value in planned state must equal the resulting new state value.
	assertPlanConsistentWithApply(h.t, "", planned, newState)
	return newState
}

func (h *proto6Harness) destroy(typeName string, resType tftypes.Object, prior tftypes.Value) {
	h.t.Helper()
	ctx := context.Background()
	nullState := tftypes.NewValue(resType, nil)

	priorDV := mustDynamicValue(h.t, resType, prior)
	nullDV := mustDynamicValue(h.t, resType, nullState)

	planResp, err := h.server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName:         typeName,
		PriorState:       &priorDV,
		ProposedNewState: &nullDV,
		Config:           &nullDV,
	})
	if err != nil {
		h.t.Fatalf("PlanResourceChange destroy err: %v", err)
	}
	assertNoProtoDiags(h.t, planResp.Diagnostics)

	planned, err := planResp.PlannedState.Unmarshal(resType)
	if err != nil {
		h.t.Fatalf("Unmarshal destroy planned state: %v", err)
	}
	if !planned.IsNull() {
		h.t.Fatalf("destroy planned state = %s, want null", planned.String())
	}

	applyResp, err := h.server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     typeName,
		PriorState:   &priorDV,
		PlannedState: &nullDV,
		Config:       &nullDV,
	})
	if err != nil {
		h.t.Fatalf("ApplyResourceChange destroy err: %v", err)
	}
	assertNoProtoDiags(h.t, applyResp.Diagnostics)

	newState, err := applyResp.NewState.Unmarshal(resType)
	if err != nil {
		h.t.Fatalf("Unmarshal destroy new state: %v", err)
	}
	if !newState.IsNull() {
		h.t.Fatalf("destroy new state = %s, want null", newState.String())
	}
}

func assertPlanConsistentWithApply(t *testing.T, path string, planned, applied tftypes.Value) {
	t.Helper()
	if !planned.IsKnown() {
		return
	}
	if planned.IsNull() {
		if !applied.IsNull() {
			t.Fatalf("inconsistent result after apply at %s: planned null, got %s", path, applied.String())
		}
		return
	}
	if applied.IsNull() || !applied.IsKnown() {
		t.Fatalf("inconsistent result after apply at %s: planned %s, got %s", path, planned.String(), applied.String())
	}

	switch planned.Type().(type) {
	case tftypes.Object:
		var pMap, aMap map[string]tftypes.Value
		_ = planned.As(&pMap)
		_ = applied.As(&aMap)
		for k, pv := range pMap {
			assertPlanConsistentWithApply(t, path+"."+k, pv, aMap[k])
		}
	case tftypes.List:
		var pElems, aElems []tftypes.Value
		_ = planned.As(&pElems)
		_ = applied.As(&aElems)
		if len(pElems) != len(aElems) {
			t.Fatalf("inconsistent list length at %s: planned %d, got %d", path, len(pElems), len(aElems))
		}
		for i := range pElems {
			assertPlanConsistentWithApply(t, fmt.Sprintf("%s[%d]", path, i), pElems[i], aElems[i])
		}
	default:
		if !planned.Equal(applied) {
			t.Fatalf("inconsistent result after apply at %s: planned %s, got %s", path, planned.String(), applied.String())
		}
	}
}

func assertNoProtoDiags(t *testing.T, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("unexpected diagnostic error: %s: %s", d.Summary, d.Detail)
		}
	}
}

func nestedObjectVal(elemType tftypes.Object, overrides map[string]tftypes.Value) tftypes.Value {
	vals := map[string]tftypes.Value{}
	for name, typ := range elemType.AttributeTypes {
		if v, ok := overrides[name]; ok {
			vals[name] = v
		} else {
			vals[name] = tftypes.NewValue(typ, nil)
		}
	}
	return tftypes.NewValue(elemType, vals)
}

func listFieldObjects(t *testing.T, obj tftypes.Value, attrName string) []map[string]tftypes.Value {
	t.Helper()
	var m map[string]tftypes.Value
	if err := obj.As(&m); err != nil {
		t.Fatalf("obj.As: %v", err)
	}
	var elems []tftypes.Value
	if err := m[attrName].As(&elems); err != nil {
		t.Fatalf("%s.As: %v", attrName, err)
	}
	res := make([]map[string]tftypes.Value, len(elems))
	for i, e := range elems {
		var em map[string]tftypes.Value
		if err := e.As(&em); err != nil {
			t.Fatalf("%s[%d].As: %v", attrName, i, err)
		}
		res[i] = em
	}
	return res
}

func mustString(t *testing.T, v tftypes.Value) string {
	t.Helper()
	if !v.IsKnown() || v.IsNull() {
		t.Fatalf("expected known non-null string, got %s", v.String())
	}
	var s string
	if err := v.As(&s); err != nil {
		t.Fatalf("As string: %v", err)
	}
	return s
}

func mustBool(t *testing.T, v tftypes.Value) bool {
	t.Helper()
	if !v.IsKnown() || v.IsNull() {
		t.Fatalf("expected known non-null bool, got %s", v.String())
	}
	var b bool
	if err := v.As(&b); err != nil {
		t.Fatalf("As bool: %v", err)
	}
	return b
}

func TestApplicationFormItemsPlanAndApply(t *testing.T) {
	h := newProto6Harness(t)
	appType := h.resourceType("application")
	signinListType := appType.AttributeTypes["signin_items"].(tftypes.List)
	signinElemType := signinListType.ElementType.(tftypes.Object)
	signupListType := appType.AttributeTypes["signup_items"].(tftypes.List)
	signupElemType := signupListType.ElementType.(tftypes.Object)

	baseConfig := func(extra map[string]tftypes.Value) tftypes.Value {
		m := map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-test"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
		}
		for k, v := range extra {
			m[k] = v
		}
		return h.buildConfig(appType, m)
	}

	// Step 1: Create application without signin_items/signup_items; Casdoor fills defaults.
	nullState := tftypes.NewValue(appType, nil)
	createCfg := baseConfig(nil)
	createPlan := h.plan("casdoor_application", appType, nullState, createCfg)
	state := h.apply("casdoor_application", appType, nullState, createPlan, createCfg)

	// Re-plan with both lists omitted must be a clean no-op.
	noopPlan := h.plan("casdoor_application", appType, state, createCfg)
	if !noopPlan.Equal(state) {
		t.Fatalf("expected no-op plan with omitted lists")
	}

	t.Run("remove_item_preserves_css_by_name", func(t *testing.T) {
		// Omit "Languages" (index 1) and hide "Forgot password?".
		// "Logo" moves from index 2 to index 1 and must keep ".login-logo-box {}", not ".login-languages {}".
		cfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfg)
		planItems := listFieldObjects(t, planned, "signin_items")
		if got := mustString(t, planItems[0]["custom_css"]); got != ".back-button {}" {
			t.Fatalf("plan Back button custom_css = %q, want .back-button {}", got)
		}
		if got := mustString(t, planItems[1]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("plan Logo custom_css = %q, want .login-logo-box {}", got)
		}
		if got := mustString(t, planItems[2]["custom_css"]); got != ".login-forget-password {}" {
			t.Fatalf("plan Forgot password? custom_css = %q, want .login-forget-password {}", got)
		}

		state = h.apply("casdoor_application", appType, state, planned, cfg)

		// Verify Casdoor received intact CSS on every item.
		saved := h.cas.get("admin/app-test")["signinItems"].([]any)
		if got := saved[1].(map[string]any)["customCss"]; got != ".login-logo-box {}" {
			t.Fatalf("saved Logo customCss = %q, want .login-logo-box {}", got)
		}
		if got := saved[2].(map[string]any)["customCss"]; got != ".login-forget-password {}" {
			t.Fatalf("saved Forgot password? customCss = %q, want .login-forget-password {}", got)
		}

		// Subsequent plan must be a clean no-op.
		if replan := h.plan("casdoor_application", appType, state, cfg); !replan.Equal(state) {
			t.Fatal("expected no-op re-plan after removing item")
		}
	})

	t.Run("reorder_items_preserves_css_by_name", func(t *testing.T) {
		cfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfg)
		planItems := listFieldObjects(t, planned, "signin_items")
		if got := mustString(t, planItems[0]["custom_css"]); got != ".login-forget-password {}" {
			t.Fatalf("plan Forgot password? custom_css = %q", got)
		}
		if got := mustString(t, planItems[1]["custom_css"]); got != ".back-button {}" {
			t.Fatalf("plan Back button custom_css = %q", got)
		}
		if got := mustString(t, planItems[2]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("plan Logo custom_css = %q", got)
		}

		state = h.apply("casdoor_application", appType, state, planned, cfg)
		if replan := h.plan("casdoor_application", appType, state, cfg); !replan.Equal(state) {
			t.Fatal("expected no-op re-plan after reordering")
		}
	})

	t.Run("append_and_insert_new_items_leave_unset_unknown_and_apply_cleanly", func(t *testing.T) {
		// Insert "Text 1" at index 0 AND append "Text 2" at the end.
		cfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 2"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfg)
		planItems := listFieldObjects(t, planned, "signin_items")

		// Inserted item at index 0 must NOT steal Forgot password?'s CSS and must stay unknown (not null).
		for _, attrName := range []string{"custom_css", "label", "placeholder", "rule"} {
			if planItems[0][attrName].IsKnown() {
				t.Fatalf("inserted Text 1.%s = %s, want unknown", attrName, planItems[0][attrName].String())
			}
			if planItems[4][attrName].IsKnown() {
				t.Fatalf("appended Text 2.%s = %s, want unknown", attrName, planItems[4][attrName].String())
			}
		}

		// Existing shifted items must keep their own CSS.
		if got := mustString(t, planItems[1]["custom_css"]); got != ".login-forget-password {}" {
			t.Fatalf("shifted Forgot password? custom_css = %q", got)
		}
		if got := mustString(t, planItems[2]["custom_css"]); got != ".back-button {}" {
			t.Fatalf("shifted Back button custom_css = %q", got)
		}
		if got := mustString(t, planItems[3]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("shifted Logo custom_css = %q", got)
		}

		// Apply must succeed with zero inconsistent-result errors.
		state = h.apply("casdoor_application", appType, state, planned, cfg)
		if replan := h.plan("casdoor_application", appType, state, cfg); !replan.Equal(state) {
			t.Fatal("expected no-op re-plan after inserting and appending items")
		}
	})

	t.Run("replace_item_at_same_index_does_not_steal_css", func(t *testing.T) {
		// Replace index 2 ("Back button") with brand-new item "Text 3" keeping list length unchanged.
		cfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 3"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 2"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfg)
		planItems := listFieldObjects(t, planned, "signin_items")
		if planItems[2]["custom_css"].IsKnown() {
			t.Fatalf("new Text 3.custom_css = %s, want unknown (must not steal Back button CSS)", planItems[2]["custom_css"].String())
		}
		if got := mustString(t, planItems[3]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("Logo custom_css = %q", got)
		}

		state = h.apply("casdoor_application", appType, state, planned, cfg)
	})

	t.Run("signup_items_shifted_preserves_options_then_clears_explicit_zeros", func(t *testing.T) {
		// Default signup_items has "Logo" at index 1; omitting "Logo" shifts "Username" (2->1) and "Email" (3->2).
		// First omit "options" on Email and assert its non-empty ["opt1", "opt2"] list is preserved across the shift.
		cfgPreserve := baseConfig(map[string]tftypes.Value{
			"signup_items": tftypes.NewValue(signupListType, []tftypes.Value{
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "ID"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Username"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Email"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfgPreserve)
		planItems := listFieldObjects(t, planned, "signup_items")

		// Username shifted from index 2 to 1: must keep its own required=true, label="User", custom_css=".signup-username {}".
		if got := mustBool(t, planItems[1]["required"]); !got {
			t.Fatal("shifted Username.required = false, want true (must not steal Logo.required=false)")
		}
		if got := mustString(t, planItems[1]["label"]); got != "User" {
			t.Fatalf("shifted Username.label = %q, want User", got)
		}
		if got := mustString(t, planItems[1]["custom_css"]); got != ".signup-username {}" {
			t.Fatalf("shifted Username.custom_css = %q, want .signup-username {}", got)
		}
		// Email shifted from index 3 to 2: must keep non-empty options=["opt1", "opt2"].
		var emailOpts []tftypes.Value
		if err := planItems[2]["options"].As(&emailOpts); err != nil {
			t.Fatalf("Email.options.As: %v", err)
		}
		if len(emailOpts) != 2 || mustString(t, emailOpts[0]) != "opt1" || mustString(t, emailOpts[1]) != "opt2" {
			t.Fatalf("shifted Email.options = %v, want [opt1 opt2]", emailOpts)
		}

		state = h.apply("casdoor_application", appType, state, planned, cfgPreserve)
		if replan := h.plan("casdoor_application", appType, state, cfgPreserve); !replan.Equal(state) {
			t.Fatal("expected no-op re-plan after shifting signup_items")
		}

		// Now explicitly clear Email's required, label, custom_css, rule, and options while keeping placeholder and regex omitted.
		emptyStrList := tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{})
		cfgClear := baseConfig(map[string]tftypes.Value{
			"signup_items": tftypes.NewValue(signupListType, []tftypes.Value{
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "ID"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Username"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Email"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"required":   tftypes.NewValue(tftypes.Bool, false),
					"label":      tftypes.NewValue(tftypes.String, ""),
					"custom_css": tftypes.NewValue(tftypes.String, ""),
					"rule":       tftypes.NewValue(tftypes.String, ""),
					"options":    emptyStrList,
				}),
			}),
		})

		planned = h.plan("casdoor_application", appType, state, cfgClear)
		planItems = listFieldObjects(t, planned, "signup_items")
		if got := mustBool(t, planItems[2]["required"]); got {
			t.Fatal("Email.required = true, want explicitly cleared false")
		}
		if got := mustString(t, planItems[2]["label"]); got != "" {
			t.Fatalf("Email.label = %q, want empty", got)
		}
		if got := mustString(t, planItems[2]["custom_css"]); got != "" {
			t.Fatalf("Email.custom_css = %q, want empty", got)
		}
		var clearedOpts []tftypes.Value
		if err := planItems[2]["options"].As(&clearedOpts); err != nil {
			t.Fatalf("cleared Email.options.As: %v", err)
		}
		if len(clearedOpts) != 0 {
			t.Fatalf("Email.options = %v, want empty list", clearedOpts)
		}
		if got := mustString(t, planItems[2]["placeholder"]); got != "you@example.com" {
			t.Fatalf("Email.placeholder = %q, want preserved you@example.com", got)
		}
		if got := mustString(t, planItems[2]["regex"]); got != "^.+@.+$" {
			t.Fatalf("Email.regex = %q, want preserved ^.+@.+$", got)
		}

		state = h.apply("casdoor_application", appType, state, planned, cfgClear)
		if replan := h.plan("casdoor_application", appType, state, cfgClear); !replan.Equal(state) {
			t.Fatal("expected no-op re-plan after explicit zero-value update")
		}
	})

	t.Run("unknown_config_values_not_overwritten_by_state", func(t *testing.T) {
		cfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
					"label":   tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfg)
		planItems := listFieldObjects(t, planned, "signin_items")

		// Explicitly unknown config attribute must remain unknown, while omitted custom_css is preserved.
		if planItems[0]["label"].IsKnown() {
			t.Fatalf("Logo.label = %s, want unknown (configured unknown)", planItems[0]["label"].String())
		}
		if got := mustString(t, planItems[0]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("Logo.custom_css = %q, want .login-logo-box {}", got)
		}
		// Unknown item name must not copy attributes from state index 1.
		if planItems[1]["custom_css"].IsKnown() {
			t.Fatalf("unknown-name item custom_css = %s, want unknown", planItems[1]["custom_css"].String())
		}
	})

	t.Run("unrelated_attribute_change_causes_no_nested_churn", func(t *testing.T) {
		cfg := baseConfig(map[string]tftypes.Value{
			"display_name": tftypes.NewValue(tftypes.String, "Renamed"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 3"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 2"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, state, cfg)
		var stateMap, planMap map[string]tftypes.Value
		_ = state.As(&stateMap)
		_ = planned.As(&planMap)
		if !planMap["signin_items"].Equal(stateMap["signin_items"]) {
			t.Fatalf("signin_items changed on unrelated display_name update:\nstate=%s\nplan=%s", stateMap["signin_items"].String(), planMap["signin_items"].String())
		}
	})

	t.Run("create_with_lists_configured_directly_preserves_server_defaults", func(t *testing.T) {
		freshCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-fresh"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Logo"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, ""),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
					"label":   tftypes.NewValue(tftypes.String, "Reset password"),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
			"signup_items": tftypes.NewValue(signupListType, []tftypes.Value{
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":     tftypes.NewValue(tftypes.String, "Email"),
					"visible":  tftypes.NewValue(tftypes.Bool, true),
					"required": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})

		planned := h.plan("casdoor_application", appType, nullState, freshCfg)
		planSignin := listFieldObjects(t, planned, "signin_items")
		if planSignin[0]["custom_css"].IsKnown() {
			t.Fatalf("create Back button.custom_css = %s, want unknown", planSignin[0]["custom_css"].String())
		}
		freshState := h.apply("casdoor_application", appType, nullState, planned, freshCfg)

		gotSignin := listFieldObjects(t, freshState, "signin_items")
		if got := mustString(t, gotSignin[0]["custom_css"]); got != ".back-button {}" {
			t.Fatalf("fresh Back button.custom_css = %q, want preserved .back-button {}", got)
		}
		if got := mustString(t, gotSignin[0]["rule"]); got != "None" {
			t.Fatalf("fresh Back button.rule = %q, want preserved None", got)
		}
		if got := mustString(t, gotSignin[1]["custom_css"]); got != "" {
			t.Fatalf("fresh Logo.custom_css = %q, want explicit empty string", got)
		}
		if got := mustString(t, gotSignin[2]["custom_css"]); got != ".login-forget-password {}" {
			t.Fatalf("fresh Forgot password?.custom_css = %q, want preserved .login-forget-password {}", got)
		}
		if got := mustString(t, gotSignin[2]["label"]); got != "Reset password" {
			t.Fatalf("fresh Forgot password?.label = %q, want Reset password", got)
		}
		if got := mustString(t, gotSignin[3]["custom_css"]); got != "" {
			t.Fatalf("fresh custom Text 1.custom_css = %q, want empty", got)
		}

		gotSignup := listFieldObjects(t, freshState, "signup_items")
		if got := mustString(t, gotSignup[0]["rule"]); got != "No verification" {
			t.Fatalf("fresh Email.rule = %q, want preserved No verification", got)
		}
		var opts []tftypes.Value
		if err := gotSignup[0]["options"].As(&opts); err != nil {
			t.Fatalf("fresh Email.options.As: %v", err)
		}
		if len(opts) != 2 || mustString(t, opts[0]) != "opt1" || mustString(t, opts[1]) != "opt2" {
			t.Fatalf("fresh Email.options = %v, want [opt1 opt2]", opts)
		}

		if replan := h.plan("casdoor_application", appType, freshState, freshCfg); !replan.Equal(freshState) {
			t.Fatal("expected no-op re-plan after create with configured lists")
		}
	})

	t.Run("create_matching_defaults_skips_redundant_update", func(t *testing.T) {
		beforeUpdates := h.cas.getUpdateCalls()
		cfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-default-match"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Back button"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Languages"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Logo"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Forgot password?"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
			}),
		})
		planned := h.plan("casdoor_application", appType, nullState, cfg)
		created := h.apply("casdoor_application", appType, nullState, planned, cfg)
		if got := h.cas.getUpdateCalls(); got != beforeUpdates {
			t.Fatalf("update-application calls = %d, want 0 when merged defaults already match", got-beforeUpdates)
		}
		if replan := h.plan("casdoor_application", appType, created, cfg); !replan.Equal(created) {
			t.Fatal("expected no-op re-plan after create matching defaults")
		}
	})

	t.Run("create_with_fully_specified_items_uses_single_add_call", func(t *testing.T) {
		beforeUpdates := h.cas.getUpdateCalls()
		cfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-full-spec"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":        tftypes.NewValue(tftypes.String, "Logo"),
					"visible":     tftypes.NewValue(tftypes.Bool, true),
					"is_custom":   tftypes.NewValue(tftypes.Bool, false),
					"label":       tftypes.NewValue(tftypes.String, ""),
					"placeholder": tftypes.NewValue(tftypes.String, ""),
					"rule":        tftypes.NewValue(tftypes.String, "None"),
					"custom_css":  tftypes.NewValue(tftypes.String, ".explicit {}"),
				}),
			}),
		})
		planned := h.plan("casdoor_application", appType, nullState, cfg)
		created := h.apply("casdoor_application", appType, nullState, planned, cfg)
		if got := h.cas.getUpdateCalls(); got != beforeUpdates {
			t.Fatalf("update-application calls = %d, want 0 when all nested attributes are specified", got-beforeUpdates)
		}
		if replan := h.plan("casdoor_application", appType, created, cfg); !replan.Equal(created) {
			t.Fatal("expected no-op re-plan")
		}
	})

	t.Run("create_records_state_if_deferred_update_fails", func(t *testing.T) {
		h.cas.setFailUpdate(true)
		defer h.cas.setFailUpdate(false)

		cfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-partial-fail"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
			}),
		})
		planned := h.plan("casdoor_application", appType, nullState, cfg)

		ctx := context.Background()
		priorDV := mustDynamicValue(t, appType, nullState)
		plannedDV := mustDynamicValue(t, appType, planned)
		cfgDV := mustDynamicValue(t, appType, cfg)
		resp, err := h.server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
			TypeName:     "casdoor_application",
			PriorState:   &priorDV,
			PlannedState: &plannedDV,
			Config:       &cfgDV,
		})
		if err != nil {
			t.Fatalf("ApplyResourceChange err: %v", err)
		}
		hasErr := false
		for _, d := range resp.Diagnostics {
			if d.Severity == tfprotov6.DiagnosticSeverityError {
				hasErr = true
			}
		}
		if !hasErr {
			t.Fatal("expected error diagnostic when deferred update fails")
		}
		gotState, err := resp.NewState.Unmarshal(appType)
		if err != nil {
			t.Fatalf("Unmarshal NewState: %v", err)
		}
		if gotState.IsNull() {
			t.Fatal("NewState must be populated on deferred update failure so Terraform does not orphan the created object")
		}
		var sm map[string]tftypes.Value
		_ = gotState.As(&sm)
		if got := mustString(t, sm["id"]); got != "admin/app-partial-fail" {
			t.Fatalf("recorded partial state id = %q, want admin/app-partial-fail", got)
		}
	})

	t.Run("duplicate_item_names_preserve_per_occurrence_and_leave_new_duplicate_unknown", func(t *testing.T) {
		dupCfg1 := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-dup"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"display_name": tftypes.NewValue(tftypes.String, "Initial"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"is_custom":  tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, "<h1>Top</h1>"),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"is_custom":  tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, "<p>Bottom</p>"),
				}),
			}),
		})
		dupPlan1 := h.plan("casdoor_application", appType, nullState, dupCfg1)
		dupState := h.apply("casdoor_application", appType, nullState, dupPlan1, dupCfg1)

		// Omit custom_css on both Text 1 entries and update an unrelated attribute.
		dupCfg2 := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-dup"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"display_name": tftypes.NewValue(tftypes.String, "Updated"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})
		dupPlan2 := h.plan("casdoor_application", appType, dupState, dupCfg2)
		planItems := listFieldObjects(t, dupPlan2, "signin_items")
		if got := mustString(t, planItems[0]["custom_css"]); got != "<h1>Top</h1>" {
			t.Fatalf("first Text 1 custom_css = %q, want <h1>Top</h1>", got)
		}
		if got := mustString(t, planItems[1]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("Logo custom_css = %q, want .login-logo-box {}", got)
		}
		if got := mustString(t, planItems[2]["custom_css"]); got != "<p>Bottom</p>" {
			t.Fatalf("second Text 1 custom_css = %q, want <p>Bottom</p>", got)
		}
		dupState = h.apply("casdoor_application", appType, dupState, dupPlan2, dupCfg2)

		// Append a 3rd "Text 1" with custom_css omitted: it must stay unknown and get "" rather than stealing CSS.
		dupCfg3 := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-dup"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"display_name": tftypes.NewValue(tftypes.String, "Updated"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Text 1"), "visible": tftypes.NewValue(tftypes.Bool, true), "is_custom": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Logo"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Text 1"), "visible": tftypes.NewValue(tftypes.Bool, true), "is_custom": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Text 1"), "visible": tftypes.NewValue(tftypes.Bool, true), "is_custom": tftypes.NewValue(tftypes.Bool, true)}),
			}),
		})
		dupPlan3 := h.plan("casdoor_application", appType, dupState, dupCfg3)
		planItems = listFieldObjects(t, dupPlan3, "signin_items")
		if got := mustString(t, planItems[0]["custom_css"]); got != "<h1>Top</h1>" {
			t.Fatalf("first Text 1 custom_css = %q, want <h1>Top</h1>", got)
		}
		if got := mustString(t, planItems[2]["custom_css"]); got != "<p>Bottom</p>" {
			t.Fatalf("second Text 1 custom_css = %q, want <p>Bottom</p>", got)
		}
		if planItems[3]["custom_css"].IsKnown() {
			t.Fatalf("third (new) Text 1 custom_css = %s, want unknown", planItems[3]["custom_css"].String())
		}
		dupState = h.apply("casdoor_application", appType, dupState, dupPlan3, dupCfg3)
		appliedItems := listFieldObjects(t, dupState, "signin_items")
		if got := mustString(t, appliedItems[3]["custom_css"]); got != "" {
			t.Fatalf("third (new) Text 1 applied custom_css = %q, want empty", got)
		}
	})

	t.Run("upgrade_from_null_list_state_without_refresh_stays_unknown_and_applies", func(t *testing.T) {
		// Simulate state created under provider v1.2.0 where signin_items and signup_items were null.
		var sm map[string]tftypes.Value
		_ = state.As(&sm)
		legacyMap := make(map[string]tftypes.Value, len(sm))
		for k, v := range sm {
			legacyMap[k] = v
		}
		legacyMap["signin_items"] = tftypes.NewValue(signinListType, nil)
		legacyMap["signup_items"] = tftypes.NewValue(signupListType, nil)
		legacyState := tftypes.NewValue(appType, legacyMap)

		// Configure signin_items while omitting signup_items (still null in legacyState).
		cfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
			}),
		})
		planned := h.plan("casdoor_application", appType, legacyState, cfg)
		var pm map[string]tftypes.Value
		_ = planned.As(&pm)
		if pm["signup_items"].IsKnown() {
			t.Fatalf("omitted signup_items with null prior state = %s, want unknown (not null)", pm["signup_items"].String())
		}
		// Apply must succeed without "was null, but now cty.ListVal(...)" and preserve Logo CSS from server.
		upgraded := h.apply("casdoor_application", appType, legacyState, planned, cfg)
		gotSignin := listFieldObjects(t, upgraded, "signin_items")
		if got := mustString(t, gotSignin[0]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("upgraded Logo.custom_css = %q, want preserved .login-logo-box {}", got)
		}
		state = upgraded
	})

	t.Run("removing_lists_from_config_while_updating_preserves_state", func(t *testing.T) {
		cfg := baseConfig(map[string]tftypes.Value{
			"display_name": tftypes.NewValue(tftypes.String, "After Omit"),
		})
		planned := h.plan("casdoor_application", appType, state, cfg)
		var stateMap, planMap map[string]tftypes.Value
		_ = state.As(&stateMap)
		_ = planned.As(&planMap)
		if !planMap["signin_items"].Equal(stateMap["signin_items"]) {
			t.Fatal("omitted signin_items must keep prior state during update")
		}
		if !planMap["signup_items"].Equal(stateMap["signup_items"]) {
			t.Fatal("omitted signup_items must keep prior state during update")
		}
		state = h.apply("casdoor_application", appType, state, planned, cfg)
	})

	t.Run("destroy_plan_stays_null", func(t *testing.T) {
		ctx := context.Background()
		priorDV := mustDynamicValue(t, appType, state)
		nullDV := mustDynamicValue(t, appType, nullState)
		resp, err := h.server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
			TypeName:         "casdoor_application",
			PriorState:       &priorDV,
			ProposedNewState: &nullDV,
			Config:           &nullDV,
		})
		if err != nil {
			t.Fatalf("PlanResourceChange destroy err: %v", err)
		}
		assertNoProtoDiags(t, resp.Diagnostics)
		planned, err := resp.PlannedState.Unmarshal(appType)
		if err != nil {
			t.Fatalf("Unmarshal destroy planned state: %v", err)
		}
		if !planned.IsNull() {
			t.Fatalf("destroy planned state = %s, want null", planned.String())
		}
	})

	t.Run("requires_replace_on_rename_preserves_default_css_without_leaking_old_css", func(t *testing.T) {
		// Create an existing application with custom signin_items CSS.
		oldCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-replace-old"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Back button"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, ".old-custom-back {}"),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Logo"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, ".old-custom-logo {}"),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, ".old-custom-forgot {}"),
				}),
			}),
		})
		oldCreatePlan := h.plan("casdoor_application", appType, nullState, oldCfg)
		oldState := h.apply("casdoor_application", appType, nullState, oldCreatePlan, oldCfg)
		oldItems := listFieldObjects(t, oldState, "signin_items")
		if got := mustString(t, oldItems[1]["custom_css"]); got != ".old-custom-logo {}" {
			t.Fatalf("old Logo.custom_css = %q, want .old-custom-logo {}", got)
		}

		// Rename the application (RequiresReplace) and omit custom_css on signin_items.
		renamedCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-replace-new"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Forgot password?"),
					"visible": tftypes.NewValue(tftypes.Bool, false),
				}),
			}),
		})

		_, replaceResp := h.planChange("casdoor_application", appType, oldState, renamedCfg)
		wantReplacePath := tftypes.NewAttributePath().WithAttributeName("name")
		if len(replaceResp.RequiresReplace) != 1 || !replaceResp.RequiresReplace[0].Equal(wantReplacePath) {
			t.Fatalf("RequiresReplace = %v, want [%s]", replaceResp.RequiresReplace, wantReplacePath)
		}

		// Terraform Core re-plans the replacement's create leg with null prior state.
		// Omitted nested attributes must stay unknown rather than leaking oldState's CSS.
		createPlan, createResp := h.planChange("casdoor_application", appType, nullState, renamedCfg)
		if len(createResp.RequiresReplace) != 0 {
			t.Fatalf("create-leg RequiresReplace = %v, want empty", createResp.RequiresReplace)
		}
		createPlanItems := listFieldObjects(t, createPlan, "signin_items")
		for i, item := range createPlanItems {
			for _, attrName := range []string{"custom_css", "rule", "label", "placeholder", "is_custom"} {
				if item[attrName].IsKnown() {
					t.Fatalf("create-leg signin_items[%d].%s = %s, want unknown (must not leak replaced instance state)", i, attrName, item[attrName].String())
				}
			}
		}

		// Execute the replacement: destroy old instance, then create the renamed instance.
		h.destroy("casdoor_application", appType, oldState)
		if h.cas.get("admin/app-replace-old") != nil {
			t.Fatal("replaced application admin/app-replace-old still exists after destroy")
		}

		newState := h.apply("casdoor_application", appType, nullState, createPlan, renamedCfg)
		var newStateMap map[string]tftypes.Value
		_ = newState.As(&newStateMap)
		if got := mustString(t, newStateMap["id"]); got != "admin/app-replace-new" {
			t.Fatalf("recreated id = %q, want admin/app-replace-new", got)
		}

		// Recreated resource must carry Casdoor's default CSS, never the replaced instance's custom CSS.
		gotItems := listFieldObjects(t, newState, "signin_items")
		if got := mustString(t, gotItems[0]["custom_css"]); got != ".back-button {}" {
			t.Fatalf("recreated Back button.custom_css = %q, want .back-button {}", got)
		}
		if got := mustString(t, gotItems[1]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("recreated Logo.custom_css = %q, want .login-logo-box {}", got)
		}
		if got := mustString(t, gotItems[2]["custom_css"]); got != ".login-forget-password {}" {
			t.Fatalf("recreated Forgot password?.custom_css = %q, want .login-forget-password {}", got)
		}
		if got := mustBool(t, gotItems[2]["visible"]); got {
			t.Fatal("recreated Forgot password?.visible = true, want false")
		}
		if got := mustString(t, gotItems[2]["rule"]); got != "None" {
			t.Fatalf("recreated Forgot password?.rule = %q, want None", got)
		}

		saved := h.cas.get("admin/app-replace-new")["signinItems"].([]any)
		if got := saved[0].(map[string]any)["customCss"]; got != ".back-button {}" {
			t.Fatalf("saved Back button customCss = %q, want .back-button {}", got)
		}
		if got := saved[1].(map[string]any)["customCss"]; got != ".login-logo-box {}" {
			t.Fatalf("saved Logo customCss = %q, want .login-logo-box {}", got)
		}
		if got := saved[2].(map[string]any)["customCss"]; got != ".login-forget-password {}" {
			t.Fatalf("saved Forgot password? customCss = %q, want .login-forget-password {}", got)
		}

		if replan := h.plan("casdoor_application", appType, newState, renamedCfg); !replan.Equal(newState) {
			t.Fatal("expected no-op re-plan after replacement")
		}
	})

	t.Run("empty_lists_rejected_by_validation_while_null_and_unknown_allowed", func(t *testing.T) {
		emptySigninCfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{}),
		})
		assertHasProtoError(t, h.validate("casdoor_application", appType, emptySigninCfg))

		emptySignupCfg := baseConfig(map[string]tftypes.Value{
			"signup_items": tftypes.NewValue(signupListType, []tftypes.Value{}),
		})
		assertHasProtoError(t, h.validate("casdoor_application", appType, emptySignupCfg))

		// Omitted (null) and unknown lists must pass validation.
		assertNoProtoDiags(t, h.validate("casdoor_application", appType, baseConfig(nil)))
		unknownListsCfg := baseConfig(map[string]tftypes.Value{
			"signin_items": tftypes.NewValue(signinListType, tftypes.UnknownValue),
			"signup_items": tftypes.NewValue(signupListType, tftypes.UnknownValue),
		})
		assertNoProtoDiags(t, h.validate("casdoor_application", appType, unknownListsCfg))
	})

	t.Run("signin_items_label_without_custom_css_guarded", func(t *testing.T) {
		// Explicit empty custom_css with non-empty label must fail both validate and plan.
		explicitEmptyCssCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-empty"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Username"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"label":      tftypes.NewValue(tftypes.String, "Your Email"),
					"custom_css": tftypes.NewValue(tftypes.String, ""),
				}),
			}),
		})
		assertHasProtoError(t, h.validate("casdoor_application", appType, explicitEmptyCssCfg))
		assertHasProtoError(t, h.planChangeRaw("casdoor_application", appType, nullState, explicitEmptyCssCfg).Diagnostics)

		// Custom item on create with label set and custom_css omitted must fail plan.
		customNoCssCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-custom"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
					"label":     tftypes.NewValue(tftypes.String, "Welcome"),
				}),
			}),
		})
		assertHasProtoError(t, h.planChangeRaw("casdoor_application", appType, nullState, customNoCssCfg).Diagnostics)

		// Custom item with dynamic unknown custom_css must be allowed at validate and plan.
		customUnknownCssCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-custom"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"is_custom":  tftypes.NewValue(tftypes.Bool, true),
					"label":      tftypes.NewValue(tftypes.String, "Welcome"),
					"custom_css": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
				}),
			}),
		})
		assertNoProtoDiags(t, h.validate("casdoor_application", appType, customUnknownCssCfg))
		h.plan("casdoor_application", appType, nullState, customUnknownCssCfg)

		// Create app with a custom item that has non-empty CSS and a Back button with empty CSS.
		lblInitCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-update"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Back button"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, ""),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"is_custom":  tftypes.NewValue(tftypes.Bool, true),
					"custom_css": tftypes.NewValue(tftypes.String, ".banner {}"),
				}),
			}),
		})
		lblState := h.apply("casdoor_application", appType, nullState, h.plan("casdoor_application", appType, nullState, lblInitCfg), lblInitCfg)

		// Updating Text 1 to set label while omitting custom_css must succeed because prior state has ".banner {}".
		lblUpdateOkCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-update"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
					"label":     tftypes.NewValue(tftypes.String, "Updated Banner"),
				}),
			}),
		})
		assertNoProtoDiags(t, h.validate("casdoor_application", appType, lblUpdateOkCfg))
		lblState = h.apply("casdoor_application", appType, lblState, h.plan("casdoor_application", appType, lblState, lblUpdateOkCfg), lblUpdateOkCfg)

		// Setting label on Back button (whose prior custom_css is "") while omitting custom_css must fail plan.
		lblPriorEmptyCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-update"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
					"label":   tftypes.NewValue(tftypes.String, "Go back"),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":      tftypes.NewValue(tftypes.String, "Text 1"),
					"visible":   tftypes.NewValue(tftypes.Bool, true),
					"is_custom": tftypes.NewValue(tftypes.Bool, true),
					"label":     tftypes.NewValue(tftypes.String, "Updated Banner"),
				}),
			}),
		})
		assertHasProtoError(t, h.planChangeRaw("casdoor_application", appType, lblState, lblPriorEmptyCfg).Diagnostics)

		// Adding a brand-new item on update with label set and custom_css omitted must fail plan.
		lblNewItemUpdateCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-update"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
				}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Logo"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
					"label":   tftypes.NewValue(tftypes.String, "Brand"),
				}),
			}),
		})
		assertHasProtoError(t, h.planChangeRaw("casdoor_application", appType, lblState, lblNewItemUpdateCfg).Diagnostics)

		// Renaming (RequiresReplace) when old Back button had custom_css="" must NOT block replacement
		// when the renamed app sets label on Back button and omits custom_css (new app gets default CSS).
		lblRenameCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-lbl-renamed"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{
					"name":    tftypes.NewValue(tftypes.String, "Back button"),
					"visible": tftypes.NewValue(tftypes.Bool, true),
					"label":   tftypes.NewValue(tftypes.String, "Go back"),
				}),
			}),
		})
		_, replaceResp := h.planChange("casdoor_application", appType, lblState, lblRenameCfg)
		wantReplacePath := tftypes.NewAttributePath().WithAttributeName("name")
		if len(replaceResp.RequiresReplace) != 1 || !replaceResp.RequiresReplace[0].Equal(wantReplacePath) {
			t.Fatalf("RequiresReplace = %v, want [%s]", replaceResp.RequiresReplace, wantReplacePath)
		}
		h.destroy("casdoor_application", appType, lblState)
		renamedState := h.apply("casdoor_application", appType, nullState, h.plan("casdoor_application", appType, nullState, lblRenameCfg), lblRenameCfg)
		renamedItems := listFieldObjects(t, renamedState, "signin_items")
		if got := mustString(t, renamedItems[0]["label"]); got != "Go back" {
			t.Fatalf("renamed Back button.label = %q, want Go back", got)
		}
		if got := mustString(t, renamedItems[0]["custom_css"]); got != ".back-button {}" {
			t.Fatalf("renamed Back button.custom_css = %q, want .back-button {}", got)
		}

		// signup_items must still allow label with empty custom_css (Casdoor does not migrate signupItems).
		signupLblCfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-signup-lbl"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signup_items": tftypes.NewValue(signupListType, []tftypes.Value{
				nestedObjectVal(signupElemType, map[string]tftypes.Value{
					"name":       tftypes.NewValue(tftypes.String, "Username"),
					"visible":    tftypes.NewValue(tftypes.Bool, true),
					"required":   tftypes.NewValue(tftypes.Bool, true),
					"label":      tftypes.NewValue(tftypes.String, "Handle"),
					"custom_css": tftypes.NewValue(tftypes.String, ""),
				}),
			}),
		})
		assertNoProtoDiags(t, h.validate("casdoor_application", appType, signupLblCfg))
		h.apply("casdoor_application", appType, nullState, h.plan("casdoor_application", appType, nullState, signupLblCfg), signupLblCfg)
	})

	t.Run("import_then_partial_update_preserves_css_and_rules", func(t *testing.T) {
		// Pre-populate an existing application in fakeCasdoorServer.
		h.cas.mu.Lock()
		h.cas.objects["admin/app-import"] = map[string]any{
			"owner":        "admin",
			"name":         "app-import",
			"organization": "acme",
			"signinItems":  defaultFakeSigninItems(),
			"signupItems":  defaultFakeSignupItems(),
		}
		h.cas.mu.Unlock()

		importedState := h.importAndRead("casdoor_application", appType, "app-import")
		cfg := h.buildConfig(appType, map[string]tftypes.Value{
			"name":         tftypes.NewValue(tftypes.String, "app-import"),
			"organization": tftypes.NewValue(tftypes.String, "acme"),
			"signin_items": tftypes.NewValue(signinListType, []tftypes.Value{
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Back button"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Logo"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signinElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Forgot password?"), "visible": tftypes.NewValue(tftypes.Bool, false)}),
			}),
			"signup_items": tftypes.NewValue(signupListType, []tftypes.Value{
				nestedObjectVal(signupElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Username"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
				nestedObjectVal(signupElemType, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "Email"), "visible": tftypes.NewValue(tftypes.Bool, true)}),
			}),
		})

		planned := h.plan("casdoor_application", appType, importedState, cfg)
		applied := h.apply("casdoor_application", appType, importedState, planned, cfg)
		gotSignin := listFieldObjects(t, applied, "signin_items")
		if got := mustString(t, gotSignin[1]["custom_css"]); got != ".login-logo-box {}" {
			t.Fatalf("imported Logo.custom_css = %q, want .login-logo-box {}", got)
		}
		if got := mustString(t, gotSignin[2]["custom_css"]); got != ".login-forget-password {}" {
			t.Fatalf("imported Forgot password?.custom_css = %q, want .login-forget-password {}", got)
		}
		gotSignup := listFieldObjects(t, applied, "signup_items")
		if got := mustString(t, gotSignup[1]["rule"]); got != "No verification" {
			t.Fatalf("imported Email.rule = %q, want No verification", got)
		}
		if replan := h.plan("casdoor_application", appType, applied, cfg); !replan.Equal(applied) {
			t.Fatal("expected no-op re-plan after import and partial update")
		}
	})
}

func TestSyncerTableColumnsValuesNoUnknownChurn(t *testing.T) {
	h := newProto6Harness(t)
	syncerType := h.resourceType("syncer")
	colsListType := syncerType.AttributeTypes["table_columns"].(tftypes.List)
	colElemType := colsListType.ElementType.(tftypes.Object)

	col := nestedObjectVal(colElemType, map[string]tftypes.Value{
		"name":         tftypes.NewValue(tftypes.String, "email"),
		"type":         tftypes.NewValue(tftypes.String, "string"),
		"casdoor_name": tftypes.NewValue(tftypes.String, "Email"),
	})

	nullState := tftypes.NewValue(syncerType, nil)
	cfg1 := h.buildConfig(syncerType, map[string]tftypes.Value{
		"name":          tftypes.NewValue(tftypes.String, "syncer-test"),
		"organization":  tftypes.NewValue(tftypes.String, "acme"),
		"type":          tftypes.NewValue(tftypes.String, "Database"),
		"table_columns": tftypes.NewValue(colsListType, []tftypes.Value{col}),
	})

	createPlan := h.plan("casdoor_syncer", syncerType, nullState, cfg1)
	createCols := listFieldObjects(t, createPlan, "table_columns")
	if !createCols[0]["values"].IsKnown() {
		t.Fatalf("create table_columns[0].values = %s, want known empty list", createCols[0]["values"].String())
	}
	state := h.apply("casdoor_syncer", syncerType, nullState, createPlan, cfg1)

	// Changing an unrelated attribute must not turn table_columns[0].values into unknown.
	cfg2 := h.buildConfig(syncerType, map[string]tftypes.Value{
		"name":          tftypes.NewValue(tftypes.String, "syncer-test"),
		"organization":  tftypes.NewValue(tftypes.String, "acme"),
		"type":          tftypes.NewValue(tftypes.String, "Database"),
		"sync_interval": tftypes.NewValue(tftypes.Number, 60),
		"table_columns": tftypes.NewValue(colsListType, []tftypes.Value{col}),
	})
	updatePlan := h.plan("casdoor_syncer", syncerType, state, cfg2)
	updateCols := listFieldObjects(t, updatePlan, "table_columns")
	if !updateCols[0]["values"].IsKnown() {
		t.Fatalf("update table_columns[0].values = %s, want known empty list (no unknown churn)", updateCols[0]["values"].String())
	}
	state = h.apply("casdoor_syncer", syncerType, state, updatePlan, cfg2)
	if replan := h.plan("casdoor_syncer", syncerType, state, cfg2); !replan.Equal(state) {
		t.Fatal("expected no-op re-plan for casdoor_syncer")
	}
}
