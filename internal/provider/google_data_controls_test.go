// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

const (
	testGoogleProject = "123456789012"
	testUserProfile   = "uprof_01EXAMPLE"
	testWorkspace     = "wrkspc_01EXAMPLE"
)

type googleDataControlsMock struct {
	mu         sync.Mutex
	server     *httptest.Server
	controls   map[string]*client.GoogleDataControls
	hidden     map[string]bool
	workspaces []string
	posts      int
}

func newGoogleDataControlsMock(t *testing.T) *googleDataControlsMock {
	t.Helper()
	m := &googleDataControlsMock{controls: map[string]*client.GoogleDataControls{}, hidden: map[string]bool{}}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.server.Close)
	return m
}

func (m *googleDataControlsMock) providerConfig() string {
	return fmt.Sprintf(`
provider "anthropic" {
  api_key     = "sk-ant-admin01-test-key"
  base_url    = %q
  max_retries = 1
}
`, m.server.URL)
}

func (m *googleDataControlsMock) seed(key string, c client.GoogleDataControls) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.controls[key] = &c
}

func (m *googleDataControlsMock) get(key string) *client.GoogleDataControls {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.controls[key]
}

var (
	googleProjectPathPattern = regexp.MustCompile(`^/v1/organizations/providers/google/projects/([0-9]+)/data_controls$`)
	userProfilePathPattern   = regexp.MustCompile(`^/v1/user_profiles/([A-Za-z0-9_-]+)/providers/google/data_controls$`)
)

func (m *googleDataControlsMock) handle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("x-api-key") == "" || r.Header.Get("anthropic-version") != client.DefaultAnthropicVersion {
		writeAPIError(w, http.StatusUnauthorized, "authentication_error", "missing credential or anthropic-version")
		return
	}
	var key, wantBeta string
	if g := googleProjectPathPattern.FindStringSubmatch(r.URL.Path); g != nil {
		key, wantBeta = g[1], client.BetaGoogleManagedDataControls
	} else if g := userProfilePathPattern.FindStringSubmatch(r.URL.Path); g != nil {
		key, wantBeta = g[1], "user-profiles-2026-09-04,google-managed-data-controls-2026-09-01"
	} else {
		writeAPIError(w, http.StatusNotFound, "not_found_error", "unknown path "+r.URL.Path)
		return
	}
	if got := strings.Join(r.Header.Values("anthropic-beta"), ","); got != wantBeta {
		writeAPIError(w, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("anthropic-beta %q, want %q", got, wantBeta))
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if ws := r.Header.Get("anthropic-workspace-id"); ws != "" {
		m.workspaces = append(m.workspaces, ws)
	}
	c, ok := m.controls[key]
	if !ok || m.hidden[key] {
		writeAPIError(w, http.StatusNotFound, "not_found_error", "data controls not found")
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			CMEK *struct {
				Type           string             `json:"type"`
				ExternalKeyIDs map[string]*string `json:"external_key_ids"`
			} `json:"cmek"`
			Storage *struct {
				Type    string                                   `json:"type"`
				Buckets map[string]*client.GoogleBucketReference `json:"buckets"`
			} `json:"storage"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (body.CMEK == nil && body.Storage == nil) {
			writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "send cmek, storage, or both")
			return
		}
		m.posts++
		next := *c
		if body.CMEK != nil {
			next.CMEK = client.GoogleCMEKControl{Type: body.CMEK.Type, ExternalKeyIDs: map[string]string{}, Status: map[string]client.GoogleRegionStatus{}}
			if body.CMEK.Type == "enabled" {
				for region, id := range c.CMEK.ExternalKeyIDs {
					next.CMEK.ExternalKeyIDs[region] = id
				}
				for region, id := range body.CMEK.ExternalKeyIDs {
					if id == nil {
						delete(next.CMEK.ExternalKeyIDs, region)
					} else {
						next.CMEK.ExternalKeyIDs[region] = *id
					}
				}
				if len(next.CMEK.ExternalKeyIDs) == 0 {
					writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "an enabled control needs a key")
					return
				}
				for region := range next.CMEK.ExternalKeyIDs {
					next.CMEK.Status[region] = client.GoogleRegionStatus{Type: "pending"}
				}
			}
		}
		if body.Storage != nil {
			next.Storage = client.GoogleStorageControl{Type: body.Storage.Type, Buckets: map[string]client.GoogleBucketReference{}, Status: map[string]client.GoogleRegionStatus{}}
			if body.Storage.Type == "enabled" {
				for region, b := range c.Storage.Buckets {
					next.Storage.Buckets[region] = b
				}
				for region, b := range body.Storage.Buckets {
					if b == nil {
						delete(next.Storage.Buckets, region)
					} else {
						next.Storage.Buckets[region] = *b
					}
				}
				if len(next.Storage.Buckets) == 0 {
					writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "an enabled control needs a bucket")
					return
				}
				for region := range next.Storage.Buckets {
					next.Storage.Status[region] = client.GoogleRegionStatus{Type: "pending"}
				}
			}
		}
		next.UpdatedAt = fmt.Sprintf("2026-11-25T00:00:%02dZ", m.posts)
		*c = next
	}
	writeJSON(w, http.StatusOK, c)
}

func disabledGoogleDataControls() client.GoogleDataControls {
	return client.GoogleDataControls{
		CMEK:      client.GoogleCMEKControl{Type: "disabled"},
		Storage:   client.GoogleStorageControl{Type: "disabled"},
		UpdatedAt: "2026-11-01T00:00:00Z",
	}
}

func TestGoogleProjectDataControls(t *testing.T) {
	mock := newGoogleDataControlsMock(t)
	seeded := disabledGoogleDataControls()
	seeded.ProjectNumber = testGoogleProject
	seeded.Type = "google_managed_project_data_controls"
	seeded.CMEK = client.GoogleCMEKControl{Type: "enabled", ExternalKeyIDs: map[string]string{"eu": "ekey_old"}}
	mock.seed(testGoogleProject, seeded)

	cfg := func(cmek, bucket string) string {
		return mock.providerConfig() + fmt.Sprintf(`
resource "anthropic_google_project_data_controls" "this" {
  project_number        = %q
  cmek_external_key_ids = %s
  storage_buckets = {
    us = {
      project_number = "210987654321"
      bucket_name    = %q
    }
  }
}
`, testGoogleProject, cmek, bucket)
	}
	const res = "anthropic_google_project_data_controls.this"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			if got := mock.get(testGoogleProject).Storage.Type; got != "enabled" {
				return fmt.Errorf("destroy changed the storage control to %q", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Create removes region eu, and its warning does not fail the apply.
			{
				Config: cfg(`{ us = "ekey_us" }`, "example-bucket"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", testGoogleProject),
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.%", "1"),
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.us", "ekey_us"),
					resource.TestCheckResourceAttr(res, "cmek_status.us", "pending"),
					resource.TestCheckResourceAttr(res, "storage_buckets.us.bucket_name", "example-bucket"),
					resource.TestCheckResourceAttr(res, "storage_status.us", "pending"),
					func(_ *terraform.State) error {
						if _, ok := mock.get(testGoogleProject).CMEK.ExternalKeyIDs["eu"]; ok {
							return fmt.Errorf("region eu was not removed on create")
						}
						return nil
					},
				),
			},
			{
				Config: cfg(`{ eu = "ekey_eu" }`, "example-bucket-2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.%", "1"),
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.eu", "ekey_eu"),
					resource.TestCheckResourceAttr(res, "storage_buckets.us.bucket_name", "example-bucket-2"),
					func(_ *terraform.State) error {
						if _, ok := mock.get(testGoogleProject).CMEK.ExternalKeyIDs["us"]; ok {
							return fmt.Errorf("region us was not removed on update")
						}
						return nil
					},
				),
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateId:     testGoogleProject,
				ImportStateVerify: true,
			},
			{
				ResourceName:  res,
				ImportState:   true,
				ImportStateId: "../123",
				ExpectError:   regexp.MustCompile(`Invalid Import Identifier`),
			},
			{
				Config: cfg(`{}`, "example-bucket-2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.%", "0"),
					resource.TestCheckResourceAttr(res, "cmek_status.%", "0"),
					func(_ *terraform.State) error {
						if got := mock.get(testGoogleProject).CMEK.Type; got != "disabled" {
							return fmt.Errorf("cmek type %q, want disabled", got)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestGoogleProjectDataControlsLeavesUnmanagedControl(t *testing.T) {
	mock := newGoogleDataControlsMock(t)
	seeded := disabledGoogleDataControls()
	seeded.ProjectNumber = testGoogleProject
	seeded.CMEK = client.GoogleCMEKControl{Type: "enabled", ExternalKeyIDs: map[string]string{"us": "ekey_keep"}}
	mock.seed(testGoogleProject, seeded)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + fmt.Sprintf(`
resource "anthropic_google_project_data_controls" "this" {
  project_number  = %q
  storage_buckets = {}
}
`, testGoogleProject),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("anthropic_google_project_data_controls.this", "cmek_external_key_ids.%"),
					resource.TestCheckResourceAttr("anthropic_google_project_data_controls.this", "storage_buckets.%", "0"),
					func(_ *terraform.State) error {
						if got := mock.get(testGoogleProject).CMEK.ExternalKeyIDs["us"]; got != "ekey_keep" {
							return fmt.Errorf("unmanaged cmek control changed, us key %q", got)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestGoogleDataControlsValidation(t *testing.T) {
	mock := newGoogleDataControlsMock(t)
	cases := map[string]struct {
		config string
		err    string
	}{
		"project number with letters": {`
resource "anthropic_google_project_data_controls" "this" {
  project_number        = "12345abc"
  cmek_external_key_ids = {}
}`, `decimal\s+digits`},
		"bucket project number": {`
resource "anthropic_google_project_data_controls" "this" {
  project_number  = "123"
  storage_buckets = { us = { project_number = "my-project", bucket_name = "b" } }
}`, `decimal\s+digits`},
		"external key id": {`
resource "anthropic_google_project_data_controls" "this" {
  project_number        = "123"
  cmek_external_key_ids = { us = "ekey/../x" }
}`, `alphanumeric`},
		"no control": {`
resource "anthropic_google_project_data_controls" "this" {
  project_number = "123"
}`, `At least one of these\s+attributes`},
		"user profile id": {`
resource "anthropic_user_profile_google_data_controls" "this" {
  user_profile_id       = "uprof_1/../x"
  cmek_external_key_ids = {}
}`, `alphanumeric`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{{
					Config:      mock.providerConfig() + tc.config,
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}

func TestUserProfileGoogleDataControls(t *testing.T) {
	mock := newGoogleDataControlsMock(t)
	seeded := disabledGoogleDataControls()
	seeded.UserProfileID = testUserProfile
	seeded.BucketLabelValue = "label-example"
	seeded.Type = "google_managed_data_controls"
	mock.seed(testUserProfile, seeded)

	cfg := func(cmek string) string {
		return mock.providerConfig() + fmt.Sprintf(`
resource "anthropic_user_profile_google_data_controls" "this" {
  user_profile_id       = %q
  workspace_id          = %q
  cmek_external_key_ids = %s
}
`, testUserProfile, testWorkspace, cmek)
	}
	const res = "anthropic_user_profile_google_data_controls.this"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			if got := mock.get(testUserProfile).CMEK.ExternalKeyIDs["eu"]; got != "ekey_eu" {
				return fmt.Errorf("destroy changed the cmek control, eu key %q", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(`{ us = "ekey_us", eu = "ekey_eu" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", testUserProfile+"/"+testWorkspace),
					resource.TestCheckResourceAttr(res, "bucket_label_value", "label-example"),
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.%", "2"),
					resource.TestCheckNoResourceAttr(res, "storage_buckets.%"),
					resource.TestCheckResourceAttr(res, "storage_status.%", "0"),
					func(_ *terraform.State) error {
						mock.mu.Lock()
						defer mock.mu.Unlock()
						for _, ws := range mock.workspaces {
							if ws != testWorkspace {
								return fmt.Errorf("anthropic-workspace-id %q, want %q", ws, testWorkspace)
							}
						}
						if len(mock.workspaces) == 0 {
							return fmt.Errorf("anthropic-workspace-id header was not sent")
						}
						return nil
					},
				),
			},
			{
				Config: cfg(`{ eu = "ekey_eu" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "cmek_external_key_ids.%", "1"),
					resource.TestCheckResourceAttr(res, "cmek_status.%", "1"),
					func(_ *terraform.State) error {
						if _, ok := mock.get(testUserProfile).CMEK.ExternalKeyIDs["us"]; ok {
							return fmt.Errorf("region us was not removed on update")
						}
						return nil
					},
				),
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateId:     testUserProfile + "/" + testWorkspace,
				ImportStateVerify: true,
			},
			{
				ResourceName:  "anthropic_user_profile_google_data_controls.this",
				ImportState:   true,
				ImportStateId: "uprof x",
				ExpectError:   regexp.MustCompile(`Invalid Import Identifier`),
			},
			{
				ResourceName:  "anthropic_user_profile_google_data_controls.this",
				ImportState:   true,
				ImportStateId: "uprof_x/../y",
				ExpectError:   regexp.MustCompile(`Invalid Import Identifier`),
			},
		},
	})
}

func TestGoogleDataControlsReadNotFound(t *testing.T) {
	mock := newGoogleDataControlsMock(t)
	project := disabledGoogleDataControls()
	project.ProjectNumber = testGoogleProject
	mock.seed(testGoogleProject, project)
	profile := disabledGoogleDataControls()
	profile.UserProfileID = testUserProfile
	mock.seed(testUserProfile, profile)

	config := mock.providerConfig() + fmt.Sprintf(`
resource "anthropic_google_project_data_controls" "this" {
  project_number        = %q
  cmek_external_key_ids = {}
}

resource "anthropic_user_profile_google_data_controls" "this" {
  user_profile_id = %q
  storage_buckets = {}
}
`, testGoogleProject, testUserProfile)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr("anthropic_user_profile_google_data_controls.this", "id", testUserProfile),
			},
			{
				PreConfig: func() {
					mock.mu.Lock()
					defer mock.mu.Unlock()
					mock.hidden[testGoogleProject] = true
					mock.hidden[testUserProfile] = true
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestApplyGoogleDataControlsCreateWarnings(t *testing.T) {
	ctx := context.Background()
	current := &client.GoogleDataControls{
		CMEK:    client.GoogleCMEKControl{Type: "enabled", ExternalKeyIDs: map[string]string{"us": "ekey_us", "eu": "ekey_eu"}},
		Storage: client.GoogleStorageControl{Type: "enabled", Buckets: map[string]client.GoogleBucketReference{"us": {ProjectNumber: testGoogleProject, BucketName: "b"}}},
	}
	get := func() (*client.GoogleDataControls, error) { return current, nil }
	update := func(client.UpdateGoogleDataControlsRequest) (*client.GoogleDataControls, error) {
		return &client.GoogleDataControls{}, nil
	}
	m := &GoogleDataControlsModel{
		// Keeps us and drops eu.
		CMEKExternalKeyIDs: types.MapValueMust(types.StringType, map[string]attr.Value{"us": types.StringValue("ekey_us")}),
		// An empty map turns storage off, which removes us.
		StorageBuckets: types.MapValueMust(types.ObjectType{AttrTypes: googleBucketAttrTypes}, map[string]attr.Value{}),
	}

	_, diags := applyGoogleDataControls(ctx, "Data Controls", true, m, get, update)
	if diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	var got []string
	for _, d := range diags.Warnings() {
		got = append(got, d.Detail())
	}
	slices.Sort(got)
	want := []string{
		"The encryption key control has regions that are not in the configuration, so create removes them: eu.",
		"The storage bucket control has regions that are not in the configuration, so create removes them: us.",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("warnings = %q, want %q", got, want)
	}
}
