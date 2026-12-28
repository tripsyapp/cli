package api

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
)

// WithBookingEmailMetadataOnly returns a copy for listing booking emails
// without retaining message bodies or attachment bytes.
func (c Client) WithBookingEmailMetadataOnly() *Client {
	c.emailMetadataOnly = true
	return &c
}

// Keep the existing map representation for pagination and the MCP output
// allow-list. Skip unneeded fields before allocating Go strings for them.
var bookingEmailFields = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(func(d *jsontext.Decoder, value *any) error {
	// The deepest metadata fields are results[i].attachments[j].filename
	// and linked itinerary IDs. Ignore deeper, malformed input.
	if d.StackDepth() > 5 {
		return d.SkipValue()
	}
	if kind, _ := d.StackIndex(d.StackDepth()); kind == jsontext.KindBeginObject {
		switch d.StackPointer().LastToken() {
		case "next", "results", "id", "date", "subject", "body_preview",
			"attachments", "filename", "mail_content_type", "activities", "hostings", "transportations":
		default:
			return d.SkipValue()
		}
	}
	if d.PeekKind() == jsontext.KindNumber {
		// Match Decoder.UseNumber so IDs larger than 2^53 round-trip.
		token, err := d.ReadToken()
		if err != nil {
			return err
		}
		*value = json.Number(token.String())
		return nil
	}
	return errors.ErrUnsupported
}))

func readBookingEmailPage(resp *http.Response, remaining *int64) (*Response, error) {
	// Count all decoded bytes, including skipped payloads, against the list limit.
	r := &io.LimitedReader{R: resp.Body, N: *remaining + 1}
	// CLI lists also support a bare array in place of a paginated object.
	var data any
	err := jsonv2.UnmarshalRead(r, &data, bookingEmailFields)
	if r.N == 0 {
		return nil, ErrResponseSizeLimit
	}
	if err != nil {
		// JSON decoder diagnostics can include private email field names or data.
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, errors.New("could not read the booking email list")
	}
	*remaining = r.N - 1
	return &Response{StatusCode: resp.StatusCode, Data: data}, nil
}
