package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
)

type emailListInput struct {
	attachmentParentInput
	SummaryOnly bool `json:"summary_only,omitempty" jsonschema:"Prefer true when browsing. Return email IDs, dates, subjects, previews, attachment metadata and linked itinerary IDs. Use tripsy_emails_show for original content and attachment bytes."`
}

func (s *service) emailsList(ctx context.Context, req *mcp.CallToolRequest, in emailListInput) (*mcp.CallToolResult, any, error) {
	path, err := attachmentPath(in.attachmentParentInput, "v2", "emails")
	if err != nil {
		return nil, nil, err
	}
	result, err := s.doAllPages(ctx, req, "GET", path, nil, nil, "Attached booking emails")
	if !in.SummaryOnly {
		return toolOutput(result, err)
	}
	if err != nil {
		// The default API error includes a snippet of the upstream body.
		if apiErr, ok := errors.AsType[*api.Error](err); ok {
			return nil, nil, &api.Error{StatusCode: apiErr.StatusCode}
		}
		return nil, nil, err
	}
	summaries, err := emailSummaries(result["data"])
	if err != nil {
		return nil, nil, err
	}
	result["data"] = summaries
	result["summary"] = "Booking email summaries. Use tripsy_emails_show for original content and attachments."
	return toolOutput(result, nil)
}

// Build new records from known metadata only, before the SDK encodes both
// structured content and its text fallback. IDs are strings ready for emailShow.
func emailSummaries(data any) (map[string]any, error) {
	root, _ := data.(map[string]any)
	rows, ok := root["results"].([]any)
	if !ok {
		return nil, fmt.Errorf("expected booking email results")
	}
	summaries := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		email, _ := row.(map[string]any)
		id := identityField(email, "id")
		if id == "" {
			return nil, fmt.Errorf("booking email did not include an id")
		}
		entry := map[string]any{"id": id}
		for _, field := range []string{"date", "subject", "body_preview"} {
			if text, ok := email[field].(string); ok {
				entry[field] = text
			}
		}
		if attachments, ok := email["attachments"].([]any); ok {
			files := make([]map[string]string, 0, len(attachments))
			for _, item := range attachments {
				attachment, _ := item.(map[string]any)
				name, _ := attachment["filename"].(string)
				mime, _ := attachment["mail_content_type"].(string)
				files = append(files, map[string]string{"filename": name, "mail_content_type": mime})
			}
			entry["attachments"] = files
			entry["attachments_count"] = len(files)
		}
		for _, field := range []string{"activities", "hostings", "transportations"} {
			if linked, ok := email[field].([]any); ok {
				ids := make([]string, 0, len(linked))
				for _, item := range linked {
					if id := identityField(item, "id"); id != "" {
						ids = append(ids, id)
					}
				}
				entry[field] = ids
			}
		}
		summaries = append(summaries, entry)
	}
	return map[string]any{"count": len(summaries), "results": summaries}, nil
}

func (s *service) emailShow(ctx context.Context, req *mcp.CallToolRequest, in attachmentShowInput) (*mcp.CallToolResult, any, error) {
	path, err := attachmentPath(in.attachmentParentInput, "v2", "emails")
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, fmt.Errorf("id is required")
	}
	return toolOutput(s.do(ctx, req, "GET", path+"/"+apiPathSegment(in.ID), nil, nil, "Attached booking email"))
}
