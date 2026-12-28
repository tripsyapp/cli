package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type emailListInput struct {
	attachmentListInput
	SummaryOnly bool `json:"summary_only,omitempty" jsonschema:"Prefer true when browsing. Return email IDs, dates, subjects, previews, attachment metadata and linked itinerary IDs. Use tripsy_emails_show for original content and attachment bytes."`
}

// The value receiver confines the projection to this list call.
func (s service) emailsList(ctx context.Context, req *mcp.CallToolRequest, in emailListInput) (*mcp.CallToolResult, any, error) {
	s.emailMetadataOnly = in.SummaryOnly
	result, err := s.listAttachments(ctx, req, in.attachmentListInput, "emails", "Attached booking emails")
	if err != nil || !in.SummaryOnly {
		return toolOutput(result, err)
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
		entry, err := emailMetadata(row)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, entry)
	}
	return map[string]any{"count": len(summaries), "results": summaries}, nil
}

func emailMetadata(data any) (map[string]any, error) {
	email, _ := data.(map[string]any)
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
	return entry, nil
}

type emailShowOptions struct {
	OmitAttachmentPayloads bool `json:"omit_attachment_payloads,omitempty" jsonschema:"Prefer true for the full email body, summary metadata, and attachment filenames and MIME types. Omit to include attachment contents and all original fields."`
}

type emailShowInput struct {
	attachmentShowInput
	emailShowOptions
}

func (s *service) emailShow(ctx context.Context, req *mcp.CallToolRequest, in emailShowInput) (*mcp.CallToolResult, any, error) {
	path, err := attachmentPath(in.attachmentParentInput, "v2", "emails")
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	return s.readEmail(ctx, req, path+"/"+apiPathSegment(in.ID), "Attached booking email", in.emailShowOptions)
}

func (s *service) readEmail(ctx context.Context, req *mcp.CallToolRequest, path, summary string, opts emailShowOptions) (*mcp.CallToolResult, any, error) {
	resp, err := s.request(ctx, req, "GET", path, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	if opts.OmitAttachmentPayloads {
		entry, err := emailMetadata(resp.Data)
		if err != nil {
			return nil, nil, err
		}
		email, _ := resp.Data.(map[string]any)
		for _, field := range []string{"content", "body", "body_html"} {
			if text, ok := email[field].(string); ok {
				entry[field] = text
			}
		}
		resp.Data = entry
		summary += " (attachment payloads omitted)"
	}
	return nil, envelope(resp, summary), nil
}
