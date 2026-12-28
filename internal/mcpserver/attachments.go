package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tripsyapp/cli/v2/internal/api"
)

// attachmentParentInput identifies a trip or one exact itinerary object within it.
type attachmentParentInput struct {
	TripID     string `json:"trip_id" jsonschema:"Trip id. The API checks access and document permissions."`
	ParentType string `json:"parent_type,omitempty" jsonschema:"trip (default), activity, hosting, or transportation. Trip lists aggregate attachments from the whole trip."`
	ParentID   string `json:"parent_id,omitempty" jsonschema:"Required for activity, hosting, or transportation. Omit for trip."`
}

type attachmentListInput struct {
	attachmentParentInput
	UpdatedSince *string `json:"updated_since,omitempty" jsonschema:"Optional RFC3339 timestamp with timezone. Fetch active records by update time with a two-day overlap. Results may repeat and omit removals. Omit to list all."`
}

func (s *service) listAttachments(ctx context.Context, req *mcp.CallToolRequest, in attachmentListInput, resource, summary string) (map[string]any, error) {
	path, err := attachmentPath(in.attachmentParentInput, "v2", resource)
	if err != nil {
		return nil, err
	}
	query, ok := api.AttachmentListQuery(in.UpdatedSince)
	if !ok {
		return nil, clientError("updated_since requires an RFC3339 timestamp with a timezone")
	}
	return s.doAllPages(ctx, req, "GET", path, query, nil, summary)
}

type attachmentShowInput struct {
	attachmentParentInput
	ID string `json:"id" jsonschema:"Attachment id from the corresponding list tool."`
}

func attachmentPath(in attachmentParentInput, version, resource string) (string, error) {
	tripID := strings.TrimSpace(in.TripID)
	if tripID == "" {
		return "", errTripIDRequired
	}
	parentType := strings.TrimSpace(in.ParentType)
	if parentType == "" {
		parentType = "trip"
	}
	parentID := strings.TrimSpace(in.ParentID)
	path := "/" + version + "/trip/" + apiPathSegment(tripID)
	switch parentType {
	case "trip":
		if parentID != "" {
			return "", clientError("omit parent_id for a trip parent")
		}
	case "activity", "hosting", "transportation":
		if parentID == "" {
			return "", clientError(fmt.Sprintf("parent_id is required for %s", parentType))
		}
		path += "/" + parentType + "/" + apiPathSegment(parentID)
	default:
		return "", clientError("parent_type must be trip, activity, hosting, or transportation")
	}
	return path + "/" + resource, nil
}

func addMoveTargets(payload map[string]any, targets map[string]*string) error {
	count := 0
	for field, value := range targets {
		if value == nil {
			continue
		}
		id := strings.TrimSpace(*value)
		if id == "" {
			return clientError(fmt.Sprintf("%s must not be empty", field))
		}
		count++
		payload[field] = id
	}
	if count > 1 {
		return clientError("supply only one move target: trip_id, activity_id, hosting_id, or transportation_id")
	}
	return nil
}
