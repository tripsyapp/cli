package mcpserver

import (
	"net/http"
	"strings"
	"testing"
)

// These expectations describe behavior, independently of the registration helpers.
var submissionAnnotationCases = []struct {
	name                             string
	readOnly, destructive, openWorld bool
}{
	{"tripsy_activities_create", false, false, false},
	{"tripsy_activities_update", false, true, false},
	{"tripsy_categories_create", false, false, false},
	{"tripsy_categories_update", false, true, false},
	{"tripsy_collaborators_delete", false, true, false},
	{"tripsy_collaborators_invite", false, true, true},
	{"tripsy_collaborators_update", false, true, false},
	{"tripsy_documents_attach", false, false, true},
	{"tripsy_documents_update", false, true, true},
	{"tripsy_documents_upload", false, false, true},
	{"tripsy_expenses_create", false, false, false},
	{"tripsy_expenses_update", false, true, false},
	{"tripsy_hostings_create", false, false, false},
	{"tripsy_hostings_update", false, true, false},
	{"tripsy_inbox_update", false, true, true},
	{"tripsy_me_update", false, true, false},
	{"tripsy_transportations_create", false, false, false},
	{"tripsy_transportations_update", false, true, false},
	{"tripsy_trips_create", false, true, true},
	{"tripsy_trips_update", false, true, false},
	{"tripsy_documents_get", true, false, false},
	{"tripsy_documents_upload_prepare", false, false, false},
	{"tripsy_trips_index", true, false, false},
	{"tripsy_trips_list", true, false, false},
	{"tripsy_trips_delete", false, true, false},
	{"tripsy_raw_request", false, true, false},
}

func TestSubmissionToolAnnotations(t *testing.T) {
	session, cleanup := connectTestSession(t, "test-token", http.NotFoundHandler())
	defer cleanup()
	listed, err := session.ListTools(testContext(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range submissionAnnotationCases {
		t.Run(tt.name, func(t *testing.T) {
			tool := findTool(listed.Tools, tt.name)
			if tool == nil || tool.Annotations == nil {
				t.Fatal("missing tool or annotations")
			}
			a := tool.Annotations
			if a.ReadOnlyHint != tt.readOnly || a.DestructiveHint == nil || *a.DestructiveHint != tt.destructive || a.OpenWorldHint == nil || *a.OpenWorldHint != tt.openWorld {
				t.Fatalf("incorrect annotations: %#v", a)
			}
			if tt.openWorld && (!strings.Contains(tool.Description, "Open-world:") || strings.Contains(tool.Description, "Closed-world:")) {
				t.Fatalf("external effects must be explained without a closed-world claim: %s", tool.Description)
			}
			if tt.destructive && !strings.Contains(tool.Description, "Destructive:") {
				t.Fatalf("destructive effects must be explained: %s", tool.Description)
			}
			if strings.HasSuffix(tt.name, "_update") && !a.IdempotentHint {
				t.Fatal("updates should retain their idempotent hint")
			}
		})
	}
}
