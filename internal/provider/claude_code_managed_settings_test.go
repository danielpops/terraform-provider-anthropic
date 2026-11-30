// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

type managedSettingsMockState struct {
	mode             string
	modeUpdatedAt    *string
	order            []string
	version          int
	groups           map[string]map[string]any
	rbacGroups       map[string]bool
	defaultSettings  map[string]any
	defaultUpdatedAt *string
	groupDeletes     int
	// forceNotFound makes the next group request with that method return 404 with the mapped error code ("" for none).
	forceNotFound map[string]string
	// conflictOnce makes the next configuration write that carries an order return 409, as if a group changed it.
	conflictOnce bool
}

func managedSettingsState(m *mockAnthropicServer) *managedSettingsMockState {
	return extraState(m, "claude_code", func() *managedSettingsMockState {
		return &managedSettingsMockState{
			mode:       "organization",
			groups:     map[string]map[string]any{},
			rbacGroups: map[string]bool{"rbac_group_test01": true, "rbac_group_test02": true},
		}
	})
}

func init() {
	extraRoutes["claude_code"] = handleClaudeCodeManagedSettings
}

func (st *managedSettingsMockState) config() client.ClaudeCodeManagedSettingsConfiguration {
	return client.ClaudeCodeManagedSettingsConfiguration{
		Mode:                  client.ClaudeCodeManagedSettingsTypeRef{Type: st.mode},
		ModeUpdatedAt:         st.modeUpdatedAt,
		RBACGroupOrder:        append([]string{}, st.order...),
		RBACGroupOrderVersion: fmt.Sprintf("v%d", st.version),
		Type:                  "claude_code_managed_settings_configuration",
	}
}

func (st *managedSettingsMockState) group(id string) client.ClaudeCodeRBACGroupManagedSettings {
	return client.ClaudeCodeRBACGroupManagedSettings{
		RBACGroupID:     id,
		RBACGroupStatus: client.ClaudeCodeManagedSettingsTypeRef{Type: "active"},
		Settings:        rawSettings(st.groups[id]),
		CreatedAt:       "2026-11-01T00:00:00Z",
		UpdatedAt:       fmt.Sprintf("2026-11-01T00:00:%02dZ", st.version),
		Type:            "claude_code_rbac_group_managed_settings",
	}
}

// decodeSettingsBody requires a "settings" key and returns its object, or nil for null.
func decodeSettingsBody(r *http.Request) (map[string]any, bool, error) {
	var body map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return nil, false, err
	}
	raw, ok := body["settings"]
	if !ok || len(body) != 1 {
		return nil, false, fmt.Errorf("body must be exactly {\"settings\": ...}")
	}
	if string(raw) == "null" {
		return nil, true, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, false, err
	}
	return doc, false, nil
}

// rawSettings re-encodes a stored document compactly with sorted keys, so responses differ from config formatting.
func rawSettings(doc map[string]any) json.RawMessage {
	b, _ := json.Marshal(doc)
	return b
}

func handleClaudeCodeManagedSettings(m *mockAnthropicServer, w http.ResponseWriter, r *http.Request, sub []string) {
	if r.Header.Get("anthropic-beta") != client.BetaClaudeCodeManagedSettings {
		writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "expected the managed settings anthropic-beta header")
		return
	}
	st := managedSettingsState(m)
	if len(sub) < 2 || sub[0] != "managed_settings" {
		writeAPIError(w, http.StatusNotFound, "not_found_error", "not found")
		return
	}
	switch {
	case sub[1] == "configuration" && len(sub) == 2:
		st.handleConfiguration(w, r)
	case sub[1] == "rbac_group_default" && len(sub) == 2:
		st.handleDefault(w, r)
	case sub[1] == "rbac_groups" && len(sub) == 3:
		st.handleGroup(w, r, sub[2])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found_error", "not found")
	}
}

func (st *managedSettingsMockState) handleConfiguration(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, st.config())
	case http.MethodPost:
		var body struct {
			Mode                  *client.ClaudeCodeManagedSettingsTypeRef `json:"mode"`
			RBACGroupOrder        []string                                 `json:"rbac_group_order"`
			RBACGroupOrderVersion *string                                  `json:"rbac_group_order_version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		if (body.RBACGroupOrder == nil) != (body.RBACGroupOrderVersion == nil) {
			writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "rbac_group_order and rbac_group_order_version go together")
			return
		}
		if body.RBACGroupOrder != nil {
			if st.conflictOnce {
				st.conflictOnce = false
				st.version++
			}
			if *body.RBACGroupOrderVersion != fmt.Sprintf("v%d", st.version) {
				writeAPIError(w, http.StatusConflict, "conflict_error", "rbac_group_order changed")
				return
			}
			want, got := slices.Sorted(slices.Values(st.order)), slices.Sorted(slices.Values(body.RBACGroupOrder))
			if !slices.Equal(want, got) {
				writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "rbac_group_order must list every RBAC Group with settings once")
				return
			}
			if !slices.Equal(st.order, body.RBACGroupOrder) {
				st.order = body.RBACGroupOrder
				st.version++
			}
		}
		if body.Mode != nil && body.Mode.Type != st.mode {
			if body.Mode.Type == "rbac_groups" && len(st.groups) == 0 && st.defaultUpdatedAt == nil {
				st.defaultSettings = map[string]any{"copied": "organization"}
				ts := "2026-11-01T00:00:00Z"
				st.defaultUpdatedAt = &ts
			}
			st.mode = body.Mode.Type
			ts := "2026-11-02T00:00:00Z"
			st.modeUpdatedAt = &ts
		}
		writeJSON(w, http.StatusOK, st.config())
	}
}

func (st *managedSettingsMockState) handleDefault(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		doc, null, err := decodeSettingsBody(r)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
		st.defaultSettings, st.defaultUpdatedAt = doc, nil
		if !null {
			ts := "2026-11-03T00:00:00Z"
			st.defaultUpdatedAt = &ts
		}
	}
	writeJSON(w, http.StatusOK, client.ClaudeCodeRBACGroupDefaultManagedSettings{
		Settings:  rawSettings(st.defaultSettings),
		UpdatedAt: st.defaultUpdatedAt,
		Type:      "claude_code_rbac_group_default_managed_settings",
	})
}

func writeNotFoundCode(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusNotFound, map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "not_found_error", "message": "not found", "details": map[string]any{"error_code": code}},
	})
}

func (st *managedSettingsMockState) handleGroup(w http.ResponseWriter, r *http.Request, id string) {
	if code, ok := st.forceNotFound[r.Method]; ok {
		delete(st.forceNotFound, r.Method)
		writeNotFoundCode(w, code)
		return
	}
	_, has := st.groups[id]
	switch r.Method {
	case http.MethodGet:
		if !has {
			writeNotFoundCode(w, client.ErrorCodeRBACGroupManagedSettingsNotFound)
			return
		}
		writeJSON(w, http.StatusOK, st.group(id))
	case http.MethodPost:
		if !st.rbacGroups[id] {
			writeNotFoundCode(w, "rbac_group_not_found")
			return
		}
		doc, null, err := decodeSettingsBody(r)
		if err != nil || null {
			writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "settings must be an object")
			return
		}
		st.groups[id] = doc
		if !has {
			st.order = append(st.order, id)
			st.version++
		}
		writeJSON(w, http.StatusOK, st.group(id))
	case http.MethodDelete:
		if !has {
			writeNotFoundCode(w, client.ErrorCodeRBACGroupManagedSettingsNotFound)
			return
		}
		st.groupDeletes++
		delete(st.groups, id)
		st.order = slices.DeleteFunc(st.order, func(s string) bool { return s == id })
		st.version++
		writeJSON(w, http.StatusOK, map[string]string{"rbac_group_id": id, "type": "claude_code_rbac_group_managed_settings_deleted"})
	}
}

func (m *mockAnthropicServer) managedSettings(fn func(st *managedSettingsMockState) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return fn(managedSettingsState(m))
}

func TestClaudeCodeManagedSettingsResources(t *testing.T) {
	mock := newMockAnthropicServer(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			return mock.managedSettings(func(st *managedSettingsMockState) error {
				if len(st.groups) != 0 || len(st.order) != 0 || st.groupDeletes != 2 {
					return fmt.Errorf("group settings left after destroy: %v (deletes %d)", st.order, st.groupDeletes)
				}
				if st.defaultUpdatedAt != nil || st.defaultSettings != nil {
					return fmt.Errorf("default settings not cleared on destroy")
				}
				if st.mode != "rbac_groups" {
					return fmt.Errorf("destroy must leave the mode unchanged, got %q", st.mode)
				}
				return nil
			})
		},
		Steps: []resource.TestStep{
			// Heredoc settings with whitespace and unsorted keys. The mock re-encodes them compactly,
			// so the empty plan after apply proves the prior string is kept on semantic equality.
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_code_managed_settings_rbac_group" "one" {
  rbac_group_id = "rbac_group_test01"
  settings      = <<-EOT
    { "permissions": { "deny": ["WebFetch"] },  "model": "example-model" }
  EOT
}

resource "anthropic_claude_code_managed_settings_rbac_group" "two" {
  rbac_group_id = "rbac_group_test02"
  settings      = <<-EOT
    {"env": {"B": "2", "A": "1"}, "cleanupPeriodDays": 9007199254740993}
  EOT
}

resource "anthropic_claude_code_managed_settings_rbac_group_default" "this" {
  settings = <<-EOT
    { "z": 1, "a": [true, null] }
  EOT
}

resource "anthropic_claude_code_managed_settings_configuration" "this" {
  mode             = "rbac_groups"
  rbac_group_order = [anthropic_claude_code_managed_settings_rbac_group.two.rbac_group_id]
  depends_on = [
    anthropic_claude_code_managed_settings_rbac_group.one,
    anthropic_claude_code_managed_settings_rbac_group_default.this,
  ]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group.one", "id", "rbac_group_test01"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group.one", "rbac_group_status", "active"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group.one", "settings",
						"{ \"permissions\": { \"deny\": [\"WebFetch\"] },  \"model\": \"example-model\" }\n"),
					resource.TestCheckResourceAttrSet("anthropic_claude_code_managed_settings_rbac_group.one", "created_at"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group.two", "settings",
						"{\"env\": {\"B\": \"2\", \"A\": \"1\"}, \"cleanupPeriodDays\": 9007199254740993}\n"),
					func(_ *terraform.State) error {
						return mock.managedSettings(func(st *managedSettingsMockState) error {
							if got := string(rawSettings(st.groups["rbac_group_test02"])); got != `{"cleanupPeriodDays":9007199254740993,"env":{"A":"1","B":"2"}}` {
								return fmt.Errorf("large integer not sent exactly: %s", got)
							}
							return nil
						})
					},
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group_default.this", "id", claudeCodeRBACGroupDefaultID),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group_default.this", "updated_at", "2026-11-03T00:00:00Z"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "mode", "rbac_groups"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "mode_updated_at", "2026-11-02T00:00:00Z"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "rbac_group_order.#", "1"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.#", "2"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.0", "rbac_group_test02"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.1", "rbac_group_test01"),
					func(_ *terraform.State) error {
						return mock.managedSettings(func(st *managedSettingsMockState) error {
							if st.defaultSettings["copied"] != nil {
								return fmt.Errorf("default settings should not be a copy of the organization settings")
							}
							return nil
						})
					},
				),
			},
			// Remove a listed group from the config and the order in one apply. The configuration
			// update runs before the group is destroyed, so the provider must still send that group.
			{
				Config: mock.providerConfig() + `
resource "anthropic_claude_code_managed_settings_rbac_group" "one" {
  rbac_group_id = "rbac_group_test01"
  settings      = jsonencode({ model = "example-model-2" })
}

resource "anthropic_claude_code_managed_settings_rbac_group_default" "this" {
  settings = jsonencode({ model = "example-model" })
}

resource "anthropic_claude_code_managed_settings_configuration" "this" {
  mode             = "rbac_groups"
  rbac_group_order = [anthropic_claude_code_managed_settings_rbac_group.one.rbac_group_id]
  depends_on       = [anthropic_claude_code_managed_settings_rbac_group_default.this]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group.one", "settings", `{"model":"example-model-2"}`),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_rbac_group_default.this", "settings", `{"model":"example-model"}`),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.#", "1"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.0", "rbac_group_test01"),
					func(_ *terraform.State) error {
						return mock.managedSettings(func(st *managedSettingsMockState) error {
							if st.groupDeletes != 1 || st.groups["rbac_group_test02"] != nil {
								return fmt.Errorf("expected rbac_group_test02 settings deleted, deletes=%d", st.groupDeletes)
							}
							return nil
						})
					},
				),
			},
			{
				ResourceName:      "anthropic_claude_code_managed_settings_rbac_group.one",
				ImportState:       true,
				ImportStateId:     "rbac_group_test01",
				ImportStateVerify: true,
			},
			{
				ResourceName:      "anthropic_claude_code_managed_settings_rbac_group_default.this",
				ImportState:       true,
				ImportStateId:     claudeCodeRBACGroupDefaultID,
				ImportStateVerify: true,
			},
			{
				ResourceName:            "anthropic_claude_code_managed_settings_configuration.this",
				ImportState:             true,
				ImportStateId:           claudeCodeManagedSettingsConfigurationID,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"rbac_group_order"},
			},
			// Reordering outside Terraform shows as drift and is put back. A second group is added outside
			// Terraform first, so the order has something to drift against. The first write gets a 409 and is retried.
			{
				PreConfig: func() {
					_ = mock.managedSettings(func(st *managedSettingsMockState) error {
						st.groups["rbac_group_test02"] = map[string]any{}
						st.order = []string{"rbac_group_test02", "rbac_group_test01"}
						st.version++
						st.conflictOnce = true
						return nil
					})
				},
				Config: mock.providerConfig() + `
resource "anthropic_claude_code_managed_settings_rbac_group" "one" {
  rbac_group_id = "rbac_group_test01"
  settings      = jsonencode({ model = "example-model-2" })
}

resource "anthropic_claude_code_managed_settings_rbac_group_default" "this" {
  settings = jsonencode({ model = "example-model" })
}

resource "anthropic_claude_code_managed_settings_configuration" "this" {
  mode             = "rbac_groups"
  rbac_group_order = [anthropic_claude_code_managed_settings_rbac_group.one.rbac_group_id]
  depends_on       = [anthropic_claude_code_managed_settings_rbac_group_default.this]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.0", "rbac_group_test01"),
					resource.TestCheckResourceAttr("anthropic_claude_code_managed_settings_configuration.this", "effective_rbac_group_order.1", "rbac_group_test02"),
					func(_ *terraform.State) error {
						// Check the injected 409 was hit, then remove the out-of-band group so CheckDestroy sees only Terraform's deletes.
						return mock.managedSettings(func(st *managedSettingsMockState) error {
							if st.conflictOnce {
								return fmt.Errorf("the configuration write never hit the injected 409")
							}
							delete(st.groups, "rbac_group_test02")
							st.order = slices.DeleteFunc(st.order, func(s string) bool { return s == "rbac_group_test02" })
							return nil
						})
					},
				),
			},
		},
	})
}

func TestClaudeCodeManagedSettingsRemovedOutsideTerraform(t *testing.T) {
	mock := newMockAnthropicServer(t)
	config := mock.providerConfig() + `
resource "anthropic_claude_code_managed_settings_rbac_group" "one" {
  rbac_group_id = "rbac_group_test01"
  settings      = jsonencode({ model = "example-model" })
}

resource "anthropic_claude_code_managed_settings_rbac_group_default" "this" {
  settings = jsonencode({ model = "example-model" })
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			// Group settings that return 404 and a default with no updated_at are removed from state and recreated.
			{
				PreConfig: func() {
					_ = mock.managedSettings(func(st *managedSettingsMockState) error {
						delete(st.groups, "rbac_group_test01")
						st.order = nil
						st.defaultSettings, st.defaultUpdatedAt = nil, nil
						return nil
					})
				},
				Config: config,
				Check: func(_ *terraform.State) error {
					return mock.managedSettings(func(st *managedSettingsMockState) error {
						if st.groups["rbac_group_test01"] == nil || st.defaultUpdatedAt == nil {
							return fmt.Errorf("settings removed outside Terraform were not recreated")
						}
						return nil
					})
				},
			},
		},
	})
}

func TestClaudeCodeManagedSettingsRBACGroupNotFoundCode(t *testing.T) {
	mock := newMockAnthropicServer(t)
	force := func(method, code string) func() {
		return func() {
			_ = mock.managedSettings(func(st *managedSettingsMockState) error {
				st.forceNotFound = map[string]string{method: code}
				return nil
			})
		}
	}
	config := mock.providerConfig() + `
resource "anthropic_claude_code_managed_settings_rbac_group" "one" {
  rbac_group_id = "rbac_group_test01"
  settings      = jsonencode({ model = "example-model" })
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			// A 404 without the managed settings error code is an error, not a removal.
			{PreConfig: force(http.MethodGet, ""), Config: config, ExpectError: regexp.MustCompile(`Error Reading Claude Code RBAC Group`)},
			{PreConfig: force(http.MethodDelete, "rbac_group_not_found"), Config: mock.providerConfig(), ExpectError: regexp.MustCompile(`Error Deleting Claude Code RBAC Group`)},
			// A 404 with the code means the settings are already gone, so the delete succeeds.
			{PreConfig: force(http.MethodDelete, client.ErrorCodeRBACGroupManagedSettingsNotFound), Config: mock.providerConfig()},
		},
	})
}

func TestSettingsDocumentHelpers(t *testing.T) {
	for _, bad := range []string{"null", "[]", `"x"`, "{", ""} {
		if _, err := expandSettingsDocument(types.StringValue(bad)); err == nil {
			t.Errorf("expected %q to be rejected", bad)
		}
	}
	doc, err := expandSettingsDocument(types.StringValue(`{}`))
	if err != nil || doc == nil {
		t.Fatalf("empty object must expand to a non-nil map: %v %v", doc, err)
	}

	sent, err := expandSettingsDocument(types.StringValue("{ \"n\": 9007199254740993 }\n"))
	if err != nil || string(sent) != `{"n":9007199254740993}` {
		t.Fatalf("expand must send compacted bytes with numbers as written: %s %v", sent, err)
	}

	prior := types.StringValue("{ \"b\": [1, 2], \"a\": {\"x\": true}, \"n\": 9007199254740993 }\n")
	if got := flattenSettingsDocument(prior, json.RawMessage(`{"a":{"x":true},"b":[1,2],"n":9007199254740993}`)); !got.Equal(prior) {
		t.Errorf("semantically equal document replaced prior: %s", got)
	}
	if got := flattenSettingsDocument(prior, json.RawMessage(`{"a":{"x":true},"b":[1,2],"n":9007199254740992}`)); got.Equal(prior) {
		t.Error("an integer differing beyond float64 precision must not compare equal")
	}
	if got := flattenSettingsDocument(prior, json.RawMessage(`{ "a": {"x": false} }`)); got.ValueString() != `{"a":{"x":false}}` {
		t.Errorf("changed document not taken from the API compacted: %s", got)
	}
	if got := flattenSettingsDocument(prior, json.RawMessage(`null`)); !got.IsNull() {
		t.Errorf("a damaged (null) document should be null, got %s", got)
	}
}

func TestDecodeSettingsObject(t *testing.T) {
	for _, in := range []string{`{"a":1}`, ` {"a":1} `, "{\"a\":1}\n"} {
		if _, err := decodeSettingsObject([]byte(in)); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
	for _, in := range []string{`{"a":1}}`, `{"a":1}]`, `{"a":1}{}`, `null`, `[]`, `{`} {
		if _, err := decodeSettingsObject([]byte(in)); err == nil {
			t.Errorf("%q: expected an error", in)
		}
	}
}
