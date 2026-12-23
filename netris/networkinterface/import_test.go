package networkinterface

import "testing"

// An import ID that is not <interface id>[:<initial tenant id>] fails before
// any API call (the client is nil here).
func TestImportRejectsBadIDs(t *testing.T) {
	for _, id := range []string{"", "swp1", "12:x", "x:3"} {
		d := Resource().TestResourceData()
		d.SetId(id)
		if _, err := resourceImport(d, nil); err == nil {
			t.Errorf("import ID %q: want an error", id)
		}
	}
}
