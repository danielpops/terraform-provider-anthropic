// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package client

import "testing"

func TestRootPath(t *testing.T) {
	got, err := rootPath("user_profiles", "uprof_01 x", "providers", "google", "data_controls")
	if err != nil || got != "/v1/user_profiles/uprof_01%20x/providers/google/data_controls" {
		t.Fatalf("rootPath = %q, %v", got, err)
	}
}
