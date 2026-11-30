// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/mozilla/terraform-provider-anthropic/internal/client"
)

type externalStorageMockState struct {
	items       map[string]client.ExternalStorage
	seq         int
	activations int
	listPages   int
	// failActivations makes that many activate calls fail.
	failActivations int
}

func externalStorageState(m *mockAnthropicServer) *externalStorageMockState {
	return extraState(m, "external_storage", func() *externalStorageMockState {
		return &externalStorageMockState{items: map[string]client.ExternalStorage{}}
	})
}

func init() {
	extraRoutes["external_storage"] = func(m *mockAnthropicServer, w http.ResponseWriter, r *http.Request, sub []string) {
		if r.Header.Get("anthropic-beta") != client.BetaExternalStorage {
			writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "expected anthropic-beta "+client.BetaExternalStorage)
			return
		}
		st := externalStorageState(m)
		if len(sub) == 0 {
			switch r.Method {
			case http.MethodGet:
				ids := make([]string, 0, len(st.items))
				for id := range st.items {
					ids = append(ids, id)
				}
				slices.Sort(ids)
				// One item per page so every list exercises next_page pagination.
				i, _ := strconv.Atoi(r.URL.Query().Get("page"))
				page := client.Page[client.ExternalStorage]{Data: []client.ExternalStorage{}}
				if i < len(ids) {
					page.Data = append(page.Data, st.items[ids[i]])
				}
				if i+1 < len(ids) {
					next := strconv.Itoa(i + 1)
					page.NextPage = &next
				}
				st.listPages++
				writeJSON(w, http.StatusOK, page)
			case http.MethodPost:
				var req client.CreateExternalStorageRequest
				_ = json.NewDecoder(r.Body).Decode(&req)
				st.seq++
				s := client.ExternalStorage{
					ID:             fmt.Sprintf("estrg_test%d", st.seq),
					CreatedAt:      "2026-11-01T00:00:00Z",
					UpdatedAt:      "2026-11-01T00:00:00Z",
					DisplayName:    req.DisplayName,
					ProviderConfig: req.ProviderConfig,
					Status:         client.ExternalStorageStatus{Type: "pending_configuration"},
					UserProfileID:  req.UserProfileID,
					Type:           "external_storage",
				}
				st.items[s.ID] = s
				writeJSON(w, http.StatusOK, s)
			}
			return
		}
		s, ok := st.items[sub[0]]
		if !ok || len(sub) > 2 || (len(sub) == 2 && sub[1] != "activate") {
			writeAPIError(w, http.StatusNotFound, "not_found_error", "external storage not found")
			return
		}
		if len(sub) == 2 {
			if r.Method != http.MethodPost {
				writeAPIError(w, http.StatusNotFound, "not_found_error", "not found")
				return
			}
			if st.failActivations > 0 {
				st.failActivations--
				writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "bucket IAM setup not found")
				return
			}
			if s.Status.Type == "pending_configuration" {
				st.activations++
				healthy, checked, version := true, "2026-11-01T01:00:00Z", "1"
				s.Status = client.ExternalStorageStatus{Type: "available", Healthy: &healthy, LastCheckedAt: &checked}
				s.SetupTemplateVersion = &version
				s.UpdatedAt = "2026-11-01T01:00:00Z"
				st.items[s.ID] = s
			}
			writeJSON(w, http.StatusOK, s)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, s)
		case http.MethodPost:
			var raw map[string]json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&raw)
			v, ok := raw["display_name"]
			if !ok || len(raw) != 1 {
				writeAPIError(w, http.StatusBadRequest, "invalid_request_error", "body must contain only display_name")
				return
			}
			var name *string
			_ = json.Unmarshal(v, &name)
			s.DisplayName = name
			s.UpdatedAt = "2026-11-02T00:00:00Z"
			st.items[s.ID] = s
			writeJSON(w, http.StatusOK, s)
		case http.MethodDelete:
			delete(st.items, s.ID)
			writeJSON(w, http.StatusOK, map[string]string{"id": s.ID, "type": "external_storage_deleted"})
		}
	}
}

func TestExternalStorage(t *testing.T) {
	mock := newMockAnthropicServer(t)
	locked := func(f func(st *externalStorageMockState)) func() {
		return func() {
			mock.mu.Lock()
			defer mock.mu.Unlock()
			f(externalStorageState(mock))
		}
	}
	cfg := func(nameLine string, activate bool) string {
		return mock.providerConfig() + fmt.Sprintf(`
resource "anthropic_external_storage" "aws" {
  %s
  activate = %t
  provider_config = {
    type        = "aws"
    bucket_name = "example-bucket"
    region      = "us-east-1"
    account_id  = "111122223333"
  }
}

resource "anthropic_external_storage" "gcp" {
  user_profile_id = "uprof_01J9ABCDEF"
  activate        = true
  provider_config = {
    type           = "gcp"
    bucket_name    = "example-gcs-bucket"
    region         = "us-east5"
    project_number = "123456789012"
  }
}

data "anthropic_external_storage" "aws" {
  id = anthropic_external_storage.aws.id
}

data "anthropic_external_storages" "all" {
  depends_on = [anthropic_external_storage.aws, anthropic_external_storage.gcp]
}
`, nameLine, activate)
	}
	const aws = "anthropic_external_storage.aws"
	const gcp = "anthropic_external_storage.gcp"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(_ *terraform.State) error {
			mock.mu.Lock()
			defer mock.mu.Unlock()
			if n := len(externalStorageState(mock).items); n != 0 {
				return fmt.Errorf("%d external storage left after destroy", n)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: cfg(`display_name = "logs"`, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(aws, "status", "pending_configuration"),
					resource.TestCheckResourceAttr(aws, "activate", "false"),
					resource.TestCheckNoResourceAttr(aws, "healthy"),
					resource.TestCheckNoResourceAttr(aws, "provider_config.project_number"),
					resource.TestCheckResourceAttr(gcp, "status", "available"),
					resource.TestCheckResourceAttr(gcp, "activate", "true"),
					resource.TestCheckResourceAttr(gcp, "healthy", "true"),
					resource.TestCheckResourceAttr(gcp, "setup_template_version", "1"),
					resource.TestCheckResourceAttr(gcp, "user_profile_id", "uprof_01J9ABCDEF"),
					resource.TestCheckResourceAttr("data.anthropic_external_storage.aws", "display_name", "logs"),
					resource.TestCheckResourceAttr("data.anthropic_external_storage.aws", "provider_config.account_id", "111122223333"),
					resource.TestCheckResourceAttr("data.anthropic_external_storages.all", "external_storages.#", "2"),
				),
			},
			{
				Config: cfg(`display_name = "renamed"`, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(aws, "id", "data.anthropic_external_storage.aws", "id"),
					resource.TestCheckResourceAttr(aws, "display_name", "renamed"),
					resource.TestCheckResourceAttr(aws, "status", "available"),
					resource.TestCheckResourceAttr(aws, "healthy", "true"),
					resource.TestCheckResourceAttr(aws, "activate", "true"),
				),
			},
			// Storage that falls back to pending reads as activate = false, so the next apply activates it again.
			{
				PreConfig: locked(func(st *externalStorageMockState) {
					for id, s := range st.items {
						if s.ProviderConfig.Type == "aws" {
							s.Status = client.ExternalStorageStatus{Type: "pending_configuration"}
							st.items[id] = s
						}
					}
				}),
				Config: cfg(`display_name = "renamed"`, true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(aws, "status", "available"),
					func(_ *terraform.State) error {
						mock.mu.Lock()
						defer mock.mu.Unlock()
						if n := externalStorageState(mock).activations; n != 3 {
							return fmt.Errorf("expected 3 activations, got %d", n)
						}
						return nil
					},
				),
			},
			{
				Config: cfg("", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(aws, "display_name"),
					resource.TestCheckNoResourceAttr("data.anthropic_external_storage.aws", "display_name"),
				),
			},
			// Setting activate back to false changes nothing in the API.
			{
				Config: cfg("", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(aws, "activate", "false"),
					resource.TestCheckResourceAttr(aws, "status", "available"),
					func(_ *terraform.State) error {
						mock.mu.Lock()
						defer mock.mu.Unlock()
						if n := externalStorageState(mock).activations; n != 3 {
							return fmt.Errorf("expected 3 activations, got %d", n)
						}
						return nil
					},
				),
			},
			// Set activate back to true so the import below verifies against it.
			{
				Config: cfg("", true),
			},
			{
				ResourceName:      aws,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:  aws,
				ImportState:   true,
				ImportStateId: "arn:aws:s3:::example-bucket",
				ExpectError:   regexp.MustCompile(`Invalid Import Identifier`),
			},
		},
	})
}

func TestExternalStorageRemovedOutsideTerraform(t *testing.T) {
	mock := newMockAnthropicServer(t)
	config := mock.providerConfig() + `
resource "anthropic_external_storage" "this" {
  provider_config = {
    type        = "aws"
    bucket_name = "example-bucket"
    region      = "us-east-1"
    account_id  = "111122223333"
  }
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					mock.mu.Lock()
					defer mock.mu.Unlock()
					clear(externalStorageState(mock).items)
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestExternalStorageActivationFailsOnCreate(t *testing.T) {
	mock := newMockAnthropicServer(t)
	mock.mu.Lock()
	externalStorageState(mock).failActivations = 1
	mock.mu.Unlock()
	config := mock.providerConfig() + `
resource "anthropic_external_storage" "this" {
  activate = true
  provider_config = {
    type        = "aws"
    bucket_name = "example-bucket"
    region      = "us-east-1"
    account_id  = "111122223333"
  }
}
`
	const res = "anthropic_external_storage.this"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// The failed activation is a warning, so the storage is kept and not tainted.
			{
				Config:             config,
				ExpectNonEmptyPlan: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "estrg_test1"),
					resource.TestCheckResourceAttr(res, "status", "pending_configuration"),
				),
			},
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "id", "estrg_test1"),
					resource.TestCheckResourceAttr(res, "activate", "true"),
					resource.TestCheckResourceAttr(res, "status", "available"),
				),
			},
		},
	})
}

func TestExternalStorageValidateConfig(t *testing.T) {
	mock := newMockAnthropicServer(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + `
resource "anthropic_external_storage" "this" {
  provider_config = {
    type           = "aws"
    bucket_name    = "example-bucket"
    region         = "us-east-1"
    project_number = "123456789012"
  }
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)account_id is required.*project_number applies only`),
			},
		},
	})
}

func TestExternalStorageListPagination(t *testing.T) {
	mock := newMockAnthropicServer(t)
	mock.mu.Lock()
	st := externalStorageState(mock)
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("estrg_seed%d", i)
		st.items[id] = client.ExternalStorage{
			ID:             id,
			ProviderConfig: client.ExternalStorageProviderConfig{Type: "aws", BucketName: "example-bucket", Region: "us-east-1", AccountID: "111122223333"},
			Status:         client.ExternalStorageStatus{Type: "pending_configuration"},
		}
	}
	mock.mu.Unlock()

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: mock.providerConfig() + `
data "anthropic_external_storages" "all" {}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.anthropic_external_storages.all", "external_storages.#", "3"),
					resource.TestCheckResourceAttr("data.anthropic_external_storages.all", "external_storages.2.id", "estrg_seed3"),
					func(_ *terraform.State) error {
						mock.mu.Lock()
						defer mock.mu.Unlock()
						if n := externalStorageState(mock).listPages; n < 3 {
							return fmt.Errorf("expected at least 3 list pages, got %d", n)
						}
						return nil
					},
				),
			},
		},
	})
}
