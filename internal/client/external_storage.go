// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package client

import (
	"context"
	"net/http"
)

const BetaExternalStorage = "efs-2026-10-01"

// ExternalStorageProviderConfig identifies the bucket. "aws" uses account_id, "gcp" uses project_number.
type ExternalStorageProviderConfig struct {
	Type          string `json:"type"`
	BucketName    string `json:"bucket_name"`
	Region        string `json:"region"`
	AccountID     string `json:"account_id,omitempty"`
	ProjectNumber string `json:"project_number,omitempty"`
}

// ExternalStorageStatus flattens the status union ("pending_configuration", "available", "active", "draining").
type ExternalStorageStatus struct {
	Type           string  `json:"type"`
	Healthy        *bool   `json:"healthy"`
	LastCheckedAt  *string `json:"last_checked_at"`
	RemovalStarted *bool   `json:"removal_started"`
}

type ExternalStorage struct {
	ID                   string                        `json:"id"`
	CreatedAt            string                        `json:"created_at"`
	UpdatedAt            string                        `json:"updated_at"`
	DisplayName          *string                       `json:"display_name"`
	ProviderConfig       ExternalStorageProviderConfig `json:"provider_config"`
	SetupTemplateVersion *string                       `json:"setup_template_version"`
	Status               ExternalStorageStatus         `json:"status"`
	UserProfileID        *string                       `json:"user_profile_id"`
	Type                 string                        `json:"type"`
}

type CreateExternalStorageRequest struct {
	ProviderConfig ExternalStorageProviderConfig `json:"provider_config"`
	DisplayName    *string                       `json:"display_name,omitempty"`
	UserProfileID  *string                       `json:"user_profile_id,omitempty"`
}

// UpdateExternalStorageRequest always sends display_name. Null clears it.
type UpdateExternalStorageRequest struct {
	DisplayName *string `json:"display_name"`
}

func (c *Client) CreateExternalStorage(ctx context.Context, req CreateExternalStorageRequest) (*ExternalStorage, error) {
	return c.externalStorageCall(ctx, http.MethodPost, req, "external_storage")
}

func (c *Client) GetExternalStorage(ctx context.Context, id string) (*ExternalStorage, error) {
	return c.externalStorageCall(ctx, http.MethodGet, nil, "external_storage", id)
}

func (c *Client) UpdateExternalStorage(ctx context.Context, id string, req UpdateExternalStorageRequest) (*ExternalStorage, error) {
	return c.externalStorageCall(ctx, http.MethodPost, req, "external_storage", id)
}

// ActivateExternalStorage verifies pending storage. Storage that is already available, active or draining comes back unchanged.
func (c *Client) ActivateExternalStorage(ctx context.Context, id string) (*ExternalStorage, error) {
	return c.externalStorageCall(ctx, http.MethodPost, nil, "external_storage", id, "activate")
}

func (c *Client) ListExternalStorage(ctx context.Context) ([]ExternalStorage, error) {
	p, err := Path("external_storage")
	if err != nil {
		return nil, err
	}
	return ListAll[ExternalStorage](ctx, c, p, nil, WithBeta(BetaExternalStorage))
}

func (c *Client) DeleteExternalStorage(ctx context.Context, id string) error {
	p, err := Path("external_storage", id)
	if err != nil {
		return err
	}
	return c.Do(ctx, http.MethodDelete, p, nil, nil, WithBeta(BetaExternalStorage))
}

func (c *Client) externalStorageCall(ctx context.Context, method string, body any, segments ...string) (*ExternalStorage, error) {
	p, err := Path(segments...)
	if err != nil {
		return nil, err
	}
	var out ExternalStorage
	if err := c.Do(ctx, method, p, body, &out, WithBeta(BetaExternalStorage)); err != nil {
		return nil, err
	}
	return &out, nil
}
