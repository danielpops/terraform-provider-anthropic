// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package client

import (
	"context"
	"encoding/json"
	"net/http"
)

const (
	// BetaClaudeCodeManagedSettings is sent by every Claude Code managed settings endpoint.
	BetaClaudeCodeManagedSettings = "ce-claude-code-managed-settings-2026-10-06"

	// ErrorCodeRBACGroupManagedSettingsNotFound is the 404 error code for an RBAC Group with no managed settings.
	ErrorCodeRBACGroupManagedSettingsNotFound = "rbac_group_managed_settings_not_found"
)

// ClaudeCodeManagedSettingsTypeRef is the {"type": "..."} shape of mode and rbac_group_status.
type ClaudeCodeManagedSettingsTypeRef struct {
	Type string `json:"type"`
}

// ClaudeCodeManagedSettingsConfiguration is the organization's managed settings mode and RBAC Group order.
type ClaudeCodeManagedSettingsConfiguration struct {
	Mode                  ClaudeCodeManagedSettingsTypeRef `json:"mode"`
	ModeUpdatedAt         *string                          `json:"mode_updated_at"`
	RBACGroupOrder        []string                         `json:"rbac_group_order"`
	RBACGroupOrderVersion string                           `json:"rbac_group_order_version"`
	Type                  string                           `json:"type"`
}

// UpdateClaudeCodeManagedSettingsConfigurationRequest changes the mode, the order, or both.
// RBACGroupOrder and RBACGroupOrderVersion must be sent together.
type UpdateClaudeCodeManagedSettingsConfigurationRequest struct {
	Mode                  *ClaudeCodeManagedSettingsTypeRef `json:"mode,omitempty"`
	RBACGroupOrder        []string                          `json:"rbac_group_order,omitempty"`
	RBACGroupOrderVersion string                            `json:"rbac_group_order_version,omitempty"`
}

// ClaudeCodeRBACGroupDefaultManagedSettings is the default settings document. Settings is JSON null when none are
// set or the stored document is damaged. UpdatedAt is nil only when none are set.
type ClaudeCodeRBACGroupDefaultManagedSettings struct {
	Settings  json.RawMessage `json:"settings"`
	UpdatedAt *string         `json:"updated_at"`
	Type      string          `json:"type"`
}

// ClaudeCodeRBACGroupManagedSettings is one RBAC Group's settings document.
type ClaudeCodeRBACGroupManagedSettings struct {
	RBACGroupID     string                           `json:"rbac_group_id"`
	RBACGroupStatus ClaudeCodeManagedSettingsTypeRef `json:"rbac_group_status"`
	Settings        json.RawMessage                  `json:"settings"`
	CreatedAt       string                           `json:"created_at"`
	UpdatedAt       string                           `json:"updated_at"`
	Type            string                           `json:"type"`
}

// ClaudeCodeManagedSettingsDocument is a write body. Settings bytes pass through unchanged, and nil encodes null,
// which clears the default settings.
type ClaudeCodeManagedSettingsDocument struct {
	Settings json.RawMessage `json:"settings"`
}

// GetClaudeCodeManagedSettingsConfiguration reads the mode and RBAC Group order.
func (c *Client) GetClaudeCodeManagedSettingsConfiguration(ctx context.Context) (*ClaudeCodeManagedSettingsConfiguration, error) {
	p, err := Path("claude_code", "managed_settings", "configuration")
	if err != nil {
		return nil, err
	}
	var out ClaudeCodeManagedSettingsConfiguration
	if err := c.Do(ctx, http.MethodGet, p, nil, &out, WithBeta(BetaClaudeCodeManagedSettings)); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateClaudeCodeManagedSettingsConfiguration changes the mode, the RBAC Group order, or both, in one write.
func (c *Client) UpdateClaudeCodeManagedSettingsConfiguration(ctx context.Context, req UpdateClaudeCodeManagedSettingsConfigurationRequest) (*ClaudeCodeManagedSettingsConfiguration, error) {
	p, err := Path("claude_code", "managed_settings", "configuration")
	if err != nil {
		return nil, err
	}
	var out ClaudeCodeManagedSettingsConfiguration
	if err := c.Do(ctx, http.MethodPost, p, req, &out, WithBeta(BetaClaudeCodeManagedSettings)); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetClaudeCodeRBACGroupDefaultManagedSettings reads the default settings.
func (c *Client) GetClaudeCodeRBACGroupDefaultManagedSettings(ctx context.Context) (*ClaudeCodeRBACGroupDefaultManagedSettings, error) {
	p, err := Path("claude_code", "managed_settings", "rbac_group_default")
	if err != nil {
		return nil, err
	}
	var out ClaudeCodeRBACGroupDefaultManagedSettings
	if err := c.Do(ctx, http.MethodGet, p, nil, &out, WithBeta(BetaClaudeCodeManagedSettings)); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetClaudeCodeRBACGroupDefaultManagedSettings replaces the default settings, or clears them when settings is nil.
func (c *Client) SetClaudeCodeRBACGroupDefaultManagedSettings(ctx context.Context, settings json.RawMessage) (*ClaudeCodeRBACGroupDefaultManagedSettings, error) {
	p, err := Path("claude_code", "managed_settings", "rbac_group_default")
	if err != nil {
		return nil, err
	}
	var out ClaudeCodeRBACGroupDefaultManagedSettings
	if err := c.Do(ctx, http.MethodPost, p, ClaudeCodeManagedSettingsDocument{Settings: settings}, &out, WithBeta(BetaClaudeCodeManagedSettings)); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetClaudeCodeRBACGroupManagedSettings reads an RBAC Group's settings.
func (c *Client) GetClaudeCodeRBACGroupManagedSettings(ctx context.Context, rbacGroupID string) (*ClaudeCodeRBACGroupManagedSettings, error) {
	p, err := Path("claude_code", "managed_settings", "rbac_groups", rbacGroupID)
	if err != nil {
		return nil, err
	}
	var out ClaudeCodeRBACGroupManagedSettings
	if err := c.Do(ctx, http.MethodGet, p, nil, &out, WithBeta(BetaClaudeCodeManagedSettings)); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetClaudeCodeRBACGroupManagedSettings creates or replaces an RBAC Group's settings.
func (c *Client) SetClaudeCodeRBACGroupManagedSettings(ctx context.Context, rbacGroupID string, settings json.RawMessage) (*ClaudeCodeRBACGroupManagedSettings, error) {
	p, err := Path("claude_code", "managed_settings", "rbac_groups", rbacGroupID)
	if err != nil {
		return nil, err
	}
	var out ClaudeCodeRBACGroupManagedSettings
	if err := c.Do(ctx, http.MethodPost, p, ClaudeCodeManagedSettingsDocument{Settings: settings}, &out, WithBeta(BetaClaudeCodeManagedSettings)); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteClaudeCodeRBACGroupManagedSettings deletes an RBAC Group's settings and removes it from the order.
func (c *Client) DeleteClaudeCodeRBACGroupManagedSettings(ctx context.Context, rbacGroupID string) error {
	p, err := Path("claude_code", "managed_settings", "rbac_groups", rbacGroupID)
	if err != nil {
		return err
	}
	return c.Do(ctx, http.MethodDelete, p, nil, nil, WithBeta(BetaClaudeCodeManagedSettings))
}
