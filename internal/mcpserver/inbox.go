package mcpserver

import (
	"context"
	"encoding/json"
	"mime"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type inboxIDInput struct {
	ID string `json:"id" jsonschema:"Automation email id from tripsy_inbox_list."`
}

type inboxShowInput struct {
	inboxIDInput
	emailShowOptions
	OnlyAttachmentType inboxAttachmentType `json:"only_attachment_type,omitempty" jsonschema:"Return one untrusted attachment by its exact unique mail_content_type (for example text/calendar), without the email body or other files. Cannot be combined with omit_attachment_payloads=true."`
}

// A supplied null or empty string must never request the default full email.
type inboxAttachmentType string

func (value *inboxAttachmentType) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if !validInboxAttachmentType(raw) {
		return clientError("only_attachment_type requires an exact MIME type")
	}
	*value = inboxAttachmentType(raw)
	return nil
}

func validInboxAttachmentType(raw string) bool {
	mediaType, _, err := mime.ParseMediaType(raw)
	return err == nil && strings.Contains(mediaType, "/") && !strings.Contains(mediaType, "*") && strings.TrimSpace(raw) == raw
}

type inboxUpdateInput struct {
	ID               string  `json:"id" jsonschema:"Automation email id from tripsy_inbox_list."`
	Subject          *string `json:"subject,omitempty" jsonschema:"Optional replacement subject. Omitted values preserve the existing subject."`
	TripID           *string `json:"trip_id,omitempty" jsonschema:"Move to this editable trip. Supply exactly one move target; omit when moving to an activity, hosting, or transportation."`
	ActivityID       *string `json:"activity_id,omitempty" jsonschema:"Move to this editable activity. Supply exactly one move target; no trip_id is needed."`
	HostingID        *string `json:"hosting_id,omitempty" jsonschema:"Move to this editable hosting (lodging). Supply exactly one move target; no trip_id is needed."`
	TransportationID *string `json:"transportation_id,omitempty" jsonschema:"Move to this editable transportation. Supply exactly one move target; no trip_id is needed."`
}

func (s *service) inboxList(ctx context.Context, req *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
	return toolOutput(s.doAllPages(ctx, req, "GET", "/v1/automation/emails", nil, nil, "Inbox emails awaiting manual review"))
}

func (s *service) inboxShow(ctx context.Context, req *mcp.CallToolRequest, in inboxShowInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	path := "/v1/automation/emails/" + apiPathSegment(in.ID)
	if in.OnlyAttachmentType != "" {
		if in.OmitAttachmentPayloads {
			return nil, nil, clientError("choose either only_attachment_type or omit_attachment_payloads")
		}
		selector := emailAttachmentSelector{MailContentType: string(in.OnlyAttachmentType)}
		return s.readEmailAttachment(ctx, req, path, in.ID, selector)
	}
	return s.readEmail(ctx, req, path, in.ID, "Inbox email "+in.ID, in.emailShowOptions)
}

func (s *service) inboxUpdate(ctx context.Context, req *mcp.CallToolRequest, in inboxUpdateInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	payload := map[string]any{}
	if in.Subject != nil {
		payload["subject"] = *in.Subject
	}
	if err := addMoveTargets(payload, map[string]*string{
		"trip_id": in.TripID, "activity_id": in.ActivityID, "hosting_id": in.HostingID, "transportation_id": in.TransportationID,
	}); err != nil {
		return nil, nil, err
	}
	if len(payload) == 0 {
		return nil, nil, clientError("subject or one move target is required")
	}
	return toolOutput(s.do(ctx, req, "PATCH", "/v1/automation/emails/"+apiPathSegment(in.ID), nil, payload, "Inbox email updated"))
}

func (s *service) inboxDelete(ctx context.Context, req *mcp.CallToolRequest, in inboxIDInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.ID) == "" {
		return nil, nil, errIDRequired
	}
	return toolOutput(s.do(ctx, req, "DELETE", "/v1/automation/emails/"+apiPathSegment(in.ID), nil, nil, "Inbox email deletion request processed"))
}
