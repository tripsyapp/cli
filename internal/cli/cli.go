package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tripsyapp/cli/v2/internal/api"
	"github.com/tripsyapp/cli/v2/internal/config"
	"github.com/tripsyapp/cli/v2/internal/coverimage"
	"github.com/tripsyapp/cli/v2/internal/output"
	"github.com/tripsyapp/cli/v2/internal/terminal"
)

type app struct {
	args   []string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	root   rootOptions
	store  *config.Store
	client *api.Client
	out    output.Options
}

type rootOptions struct {
	JSON      bool
	Quiet     bool
	APIBase   string
	Token     string
	ConfigDir string
	Help      bool
	Agent     bool
	Version   bool
}

func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	root, remaining, err := parseRootFlags(args)
	if err != nil {
		_ = output.RenderError(stderr, output.Options{JSON: root.JSON, Quiet: root.Quiet, IsTerminal: isTerminal(stderr)}, err.Error())
		return 2
	}

	if shouldRunWithoutConfig(root, remaining) {
		a := &app{
			args:   remaining,
			stdin:  stdin,
			stdout: stdout,
			stderr: stderr,
			root:   root,
			out: output.Options{
				JSON:       root.JSON,
				Quiet:      root.Quiet,
				IsTerminal: isTerminal(stdout),
			},
		}
		if err := a.execute(context.Background()); err != nil {
			return a.fail(err)
		}
		return 0
	}

	store := config.NewStore(root.ConfigDir)
	override := firstNonEmpty(root.APIBase, os.Getenv("TRIPSY_API_BASE"))
	supplied := firstNonEmpty(root.Token, os.Getenv("TRIPSY_TOKEN"))
	credentials, err := store.LoadForAPI(override, api.DefaultBaseURL, supplied != "")
	if err != nil {
		_ = output.RenderError(stderr, output.Options{JSON: root.JSON, Quiet: root.Quiet, IsTerminal: isTerminal(stderr)}, err.Error())
		return 1
	}

	baseURL := firstNonEmpty(override, credentials.BaseURL, api.DefaultBaseURL)
	token := firstNonEmpty(supplied, credentials.Token)

	a := &app{
		args:   remaining,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
		root:   root,
		store:  store,
		client: api.NewClient(baseURL, token),
		out: output.Options{
			JSON:       root.JSON,
			Quiet:      root.Quiet,
			IsTerminal: isTerminal(stdout),
		},
	}

	if err := a.execute(context.Background()); err != nil {
		return a.fail(err)
	}
	return 0
}

func shouldRunWithoutConfig(root rootOptions, args []string) bool {
	if root.Version || root.Help {
		return true
	}
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "commands", "help", "version":
		return true
	default:
		return false
	}
}

var commandAliases = map[string]string{
	"trip":           "trips",
	"hosting":        "hostings",
	"activity":       "activities",
	"transportation": "transportations",
	"expense":        "expenses",
	"category":       "categories",
	"email":          "emails",
	"document":       "documents",
	"docs":           "documents",
	"upload":         "uploads",
}

func (a *app) execute(ctx context.Context) error {
	if a.root.Version {
		return a.version()
	}
	if len(a.args) > 0 && a.args[0] == "help" {
		return a.handleHelp(a.args[1:])
	}
	if a.root.Help || len(a.args) == 0 {
		return a.handleHelp(a.args)
	}

	switch cmp.Or(commandAliases[a.args[0]], a.args[0]) {
	case "auth":
		return a.auth(ctx, a.args[1:])
	case "me":
		return a.me(ctx, a.args[1:])
	case "trips":
		return a.trips(ctx, a.args[1:])
	case "hostings":
		return a.resource(ctx, hostingResource, a.args[1:])
	case "activities":
		return a.resource(ctx, activityResource, a.args[1:])
	case "transportations":
		return a.resource(ctx, transportationResource, a.args[1:])
	case "expenses":
		return a.resource(ctx, expenseResource, a.args[1:])
	case "categories":
		return a.categories(ctx, a.args[1:])
	case "collaborators":
		return a.collaborators(ctx, a.args[1:])
	case "guests":
		return a.guests(ctx, a.args[1:])
	case "emails":
		return a.emails(ctx, a.args[1:])
	case "booking-emails":
		return a.attachmentRead(ctx, "emails", a.args[1:])
	case "inbox":
		return a.inbox(ctx, a.args[1:])
	case "documents":
		return a.documents(ctx, a.args[1:])
	case "uploads":
		return a.uploads(ctx, a.args[1:])
	case "request":
		return a.rawRequest(ctx, a.args[1:])
	case "commands":
		return a.render(output.Result{Data: commandCatalog(), Summary: "Tripsy CLI commands", Human: commandsHuman()})
	case "doctor":
		return a.doctor(ctx, a.args[1:])
	case "version":
		return a.version()
	default:
		return usageError("unknown command %q", a.args[0])
	}
}

func (a *app) version() error {
	if a.root.JSON || a.root.Quiet {
		return a.render(output.Result{
			Data: map[string]any{
				"version": Version,
				"commit":  Commit,
				"date":    Date,
			},
			Summary: versionString(),
		})
	}
	_, err := fmt.Fprintln(a.stdout, versionString())
	return err
}

func (a *app) handleHelp(args []string) error {
	if len(args) == 0 {
		if a.root.Agent {
			return a.render(output.Result{Data: commandCatalog(), Summary: "Agent command catalog"})
		}
		return a.render(output.Result{Data: commandCatalog(), Summary: "Tripsy CLI commands", Human: rootHelp()})
	}
	spec, ok := findCommand(args[0])
	if !ok {
		return usageError("unknown command %q", args[0])
	}
	result := output.Result{Data: spec, Summary: spec.Summary}
	if !a.root.Agent {
		result.Human = commandHelp(spec)
	}
	return a.render(result)
}

func (a *app) render(result output.Result) error {
	return output.Render(a.stdout, a.out, result)
}

func (a *app) fail(err error) int {
	message := userFacingError(err)
	_ = output.RenderError(a.stderr, output.Options{JSON: a.root.JSON, Quiet: a.root.Quiet, IsTerminal: isTerminal(a.stderr)}, message)
	if errors.As(err, &usageErr{}) {
		return 2
	}
	return 1
}

func parseRootFlags(args []string) (rootOptions, []string, error) {
	var opts rootOptions
	remaining := make([]string, 0, len(args))

	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, inline := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			remaining = append(remaining, args[i+1:]...)
			return opts, remaining, nil
		case arg == "--json":
			opts.JSON = true
		case arg == "--quiet":
			opts.Quiet = true
		case arg == "--help" || arg == "-h":
			opts.Help = true
		case arg == "--version" || arg == "-v":
			opts.Version = true
		case arg == "--agent":
			opts.Agent = true
		case name == "--api-base" || name == "--token" || name == "--config-dir":
			if !inline {
				if i+1 >= len(args) {
					return opts, nil, usageError("%s requires a value", name)
				}
				i++
				value = args[i]
			}
			switch name {
			case "--api-base":
				opts.APIBase = value
			case "--config-dir":
				opts.ConfigDir = value
			case "--token":
				if len(remaining) >= 3 && slices.Equal(remaining[:3], []string{"auth", "token", "set"}) {
					if !inline && strings.HasPrefix(value, "-") {
						return opts, nil, usageError("--token requires a value")
					}
					remaining = append(remaining, "--token="+value)
				} else {
					opts.Token = value
				}
			}
		default:
			remaining = append(remaining, arg)
		}
	}
	return opts, remaining, nil
}

func isTerminal(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && (info.Mode()&os.ModeCharDevice) != 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

type usageErr struct {
	message string
}

func (e usageErr) Error() string {
	return e.message
}

func usageError(format string, args ...any) error {
	return usageErr{message: fmt.Sprintf(format, args...)}
}

func userFacingError(err error) string {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		if message := extractAPIMessage(apiErr.Data); message != "" {
			return fmt.Sprintf("HTTP %d: %s", apiErr.StatusCode, message)
		}
	}
	return err.Error()
}

func extractAPIMessage(data any) string {
	switch value := data.(type) {
	case map[string]any:
		for _, key := range []string{"detail", "error"} {
			if item, ok := value[key]; ok {
				return fmt.Sprint(item)
			}
		}
		if item, ok := value["non_field_errors"]; ok {
			return formatValue(item)
		}
		return formatValue(value)
	case string:
		return strings.TrimSpace(value)
	default:
		return ""
	}
}

type flagSet struct {
	values      map[string][]string
	positionals []string
}

func parseFlags(args []string, boolFlags ...string) (*flagSet, error) {
	bools := map[string]bool{}
	for _, name := range boolFlags {
		bools[name] = true
	}
	fs := &flagSet{values: map[string][]string{}}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			fs.positionals = append(fs.positionals, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "--") || arg == "-" {
			fs.positionals = append(fs.positionals, arg)
			continue
		}

		nameValue := strings.TrimPrefix(arg, "--")
		name, value, hasValue := strings.Cut(nameValue, "=")
		if name == "" {
			return nil, usageError("invalid empty flag")
		}
		if !hasValue {
			if bools[name] || name == "strict" {
				value = "true"
			} else {
				if i+1 >= len(args) {
					return nil, usageError("--%s requires a value", name)
				}
				i++
				value = args[i]
			}
		}
		fs.values[name] = append(fs.values[name], value)
	}

	return fs, nil
}

func (fs *flagSet) Has(name string) bool {
	_, ok := fs.values[name]
	return ok
}

func (fs *flagSet) String(name string) string {
	values := fs.values[name]
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

func (fs *flagSet) All(name string) []string {
	return append([]string(nil), fs.values[name]...)
}

func (fs *flagSet) Bool(name string) bool {
	value := fs.String(name)
	return value == "true" || value == "1" || strings.EqualFold(value, "yes")
}

func (fs *flagSet) TripID() string {
	return firstNonEmpty(fs.String("trip"), fs.String("in"))
}

func decodePayload(raw string, target any) error {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected a single JSON value")
	}
	return nil
}

func buildPayload(fs *flagSet, allowed []string, options ...string) (map[string]any, error) {
	if err := validateFlags(fs, slices.Concat([]string{"strict", "set", "data"}, options, allowed)); err != nil {
		return nil, err
	}
	return payloadFromFlags(fs, allowed)
}

func payloadFromFlags(fs *flagSet, allowed []string) (map[string]any, error) {
	payload := map[string]any{}
	if fs.Has("data") {
		if err := decodePayload(fs.String("data"), &payload); err != nil {
			return nil, usageError("--data must be a JSON object: %s", err)
		}
		if payload == nil {
			return nil, usageError("--data must be a JSON object")
		}
	}

	for _, field := range allowed {
		flagName := strings.ReplaceAll(field, "_", "-")
		if fs.Has(flagName) {
			raw := fs.String(flagName)
			value := parseValue(raw)
			switch field {
			case "provider_reservation_code", "transport_number", "actual_transport_number", "seat_number", "coach_number", "room_number", "phone", "departure_gate", "arrival_gate", "departure_terminal", "arrival_terminal", "name", "title", "subject":
				if _, ok := value.(string); !ok && value != nil {
					value = strings.TrimSpace(raw)
				}
			}
			payload[field] = value
		}
	}

	for _, pair := range fs.All("set") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, usageError("--set must use key=value")
		}
		payload[key] = parseValue(value)
	}

	return payload, nil
}

func coercePayloadStrings(payload map[string]any, fields ...string) {
	for _, field := range fields {
		value, ok := payload[field]
		if ok && value != nil {
			payload[field] = fmt.Sprint(value)
		}
	}
}

func parseValue(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if !json.Valid([]byte(value)) {
		return value
	}

	var parsed any
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err == nil {
		return parsed
	}
	return value
}

func commonListQuery(fs *flagSet) url.Values {
	query := url.Values{}
	if fs.Bool("deleted") {
		query.Set("deleted", "true")
	}
	if value := fs.String("updated-since"); value != "" {
		query.Set("updatedSince", value)
	}
	if value := fs.String("fields"); value != "" {
		query.Set("fields", value)
	}
	if value := firstNonEmpty(fs.String("fields-exclude"), fs.String("without-fields")); value != "" {
		query.Set("fields!", value)
	}
	return query
}

func apiPathSegment(value string) string {
	return url.PathEscape(strings.TrimSpace(value))
}

func requireToken(client *api.Client) error {
	if strings.TrimSpace(client.Token) == "" {
		return errors.New("not authenticated; run `tripsy auth login` or set TRIPSY_TOKEN")
	}
	return nil
}

func requestData(resp *api.Response) any {
	if resp == nil {
		return nil
	}
	return resp.Data
}

func formatValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, fmt.Sprint(item))
		}
		return strings.Join(parts, ", ")
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	}
}

func objectMap(data any) map[string]any {
	item, _ := data.(map[string]any)
	return item
}

func (a *app) currentUserID(ctx context.Context) (string, error) {
	resp, err := a.client.Request(ctx, "GET", "/v1/me", nil, nil)
	if err != nil {
		return "", err
	}
	id := valueString(resp.Data, "id")
	if id == "" {
		return "", fmt.Errorf("current user response did not include id")
	}
	return id, nil
}

func results(data any) []any {
	if root, ok := data.(map[string]any); ok {
		if items, ok := root["results"].([]any); ok {
			return items
		}
	}
	if items, ok := data.([]any); ok {
		return items
	}
	return nil
}

func valueString(item any, key string) string {
	object, ok := item.(map[string]any)
	if !ok {
		return ""
	}
	value, ok := object[key]
	if !ok || value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func formatObjects(title string, data any, columns ...string) string {
	items := results(data)
	if len(items) == 0 {
		return "No " + strings.ToLower(title) + ".\n"
	}

	zones := displayZones{}
	var b strings.Builder
	b.WriteString(title)
	b.WriteString("\n")
	for _, item := range items {
		parts := make([]string, 0, len(columns))
		for _, column := range columns {
			if value, ok := zones.field(objectMap(item), column); ok && value != nil && value != "" {
				parts = append(parts, fmt.Sprint(value))
			}
		}
		if len(parts) == 0 && objectMap(item)["has_dates"] == false {
			parts = append(parts, "Undated trip")
		}
		if len(parts) == 0 {
			parts = append(parts, formatValue(item))
		}
		b.WriteString("  ")
		b.WriteString(strings.Join(parts, "  "))
		b.WriteString("\n")
	}
	return b.String()
}

func formatObject(title string, data any, fields ...string) string {
	object, ok := data.(map[string]any)
	if !ok {
		return output.Pretty(data) + "\n"
	}

	zones := displayZones{}
	var b strings.Builder
	if title != "" {
		b.WriteString(title)
		b.WriteString("\n")
	}
	for _, field := range fields {
		value, ok := zones.field(object, field)
		if !ok || value == nil {
			continue
		}
		b.WriteString("  ")
		b.WriteString(field)
		b.WriteString(": ")
		b.WriteString(fmt.Sprint(value))
		b.WriteString("\n")
	}
	return b.String()
}

func formatFullObject(title string, data any, preferredFields ...string) string {
	var b strings.Builder
	displayZones{}.writeFullObject(&b, title, data, preferredFields)
	return b.String()
}

func (zones displayZones) writeFullObject(b *strings.Builder, title string, data any, preferredFields []string) {
	object, ok := data.(map[string]any)
	if !ok {
		b.WriteString(output.Pretty(data))
		b.WriteByte('\n')
		return
	}

	if title != "" {
		b.WriteString(title)
		b.WriteString("\n")
	}
	for _, key := range orderedKeys(object, preferredFields) {
		value, ok := zones.field(object, key)
		if !ok {
			continue
		}
		b.WriteString("  ")
		b.WriteString(key)
		b.WriteString(":")

		if isDetailScalar(value) {
			b.WriteString(" ")
			b.WriteString(formatDetailScalar(value))
			b.WriteString("\n")
			continue
		}
		b.WriteString("\n")
		b.WriteString(indent(output.Pretty(value), "    "))
		b.WriteString("\n")
	}
}

func orderedKeys(object map[string]any, preferredFields []string) []string {
	seen := map[string]bool{}
	keys := make([]string, 0, len(object))
	for _, key := range preferredFields {
		if _, ok := object[key]; ok {
			keys = append(keys, key)
			seen[key] = true
		}
	}

	remaining := make([]string, 0, len(object)-len(keys))
	for key := range object {
		if !seen[key] {
			remaining = append(remaining, key)
		}
	}
	sort.Strings(remaining)
	return append(keys, remaining...)
}

func isDetailScalar(value any) bool {
	switch value.(type) {
	case nil, string, bool, int, int64, float64, json.Number:
		return true
	default:
		return false
	}
}

func formatDetailScalar(value any) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprint(value)
}

func indent(value, prefix string) string {
	lines := strings.Split(strings.TrimRight(value, "\n"), "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

func (a *app) auth(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError("auth requires a subcommand: login, logout, status, token, reset-password, change-password")
	}

	switch args[0] {
	case "login":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		username := firstNonEmpty(fs.String("username"), fs.String("email"))
		if username == "" && len(fs.positionals) > 0 {
			username = fs.positionals[0]
		}
		if username == "" {
			return usageError("auth login requires --username")
		}

		password := fs.String("password")
		if !fs.Has("password") {
			password = os.Getenv("TRIPSY_PASSWORD")
		}
		if password == "" && !fs.Has("password") {
			fmt.Fprint(a.stderr, "Password: ")
			value, hidden, err := terminal.ReadPassword(a.stdin)
			if hidden {
				fmt.Fprintln(a.stderr)
			}
			if err != nil {
				return err
			}
			password = value
		}
		if password == "" {
			return usageError("auth login requires --password or TRIPSY_PASSWORD")
		}

		publicClient := api.NewClient(a.client.BaseURL, "")
		resp, err := publicClient.Request(ctx, "POST", "/auth", nil, map[string]any{
			"username": username,
			"password": password,
		})
		if err != nil {
			return err
		}
		token := firstNonEmpty(valueString(resp.Data, "token"), valueString(resp.Data, "key"))
		if token == "" {
			return errors.New("login response did not include a token")
		}
		if err := a.store.SaveCredentials(config.Credentials{Token: token, BaseURL: savedBaseURL(a.client.BaseURL)}); err != nil {
			return err
		}
		a.client.Token = token
		return a.render(output.Result{
			Data:    map[string]any{"authenticated": true},
			Summary: "Logged in",
			Human:   "Logged in to Tripsy.\n",
		})

	case "logout":
		fs, err := parseFlags(args[1:], "local")
		if err != nil {
			return err
		}
		var remoteErr error
		if !fs.Bool("local") && strings.TrimSpace(a.client.Token) != "" {
			_, remoteErr = a.client.Request(ctx, "POST", "/auth/logout/", nil, nil)
		}
		if err := a.store.ClearCredentials(); err != nil {
			return err
		}
		a.client.Token = ""
		if remoteErr != nil {
			return errors.New("local credentials cleared, remote logout could not be confirmed")
		}
		return a.render(output.Result{
			Data:    map[string]any{"authenticated": false},
			Summary: "Logged out",
			Human:   "Logged out of Tripsy.\n",
		})

	case "status":
		if strings.TrimSpace(a.client.Token) == "" {
			return a.render(output.Result{
				Data:    map[string]any{"authenticated": false, "api_base": a.client.BaseURL},
				Summary: "Not logged in",
				Human:   "Not logged in.\n",
			})
		}
		resp, err := a.client.Request(ctx, "GET", "/v1/me", nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: "Authenticated",
			FormatHuman: func() string {
				return formatObject("Authenticated as", resp.Data, "id", "name", "email", "username", "timezone")
			},
		})

	case "token":
		return a.authToken(args[1:])

	case "reset-password":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		email := fs.String("email")
		if email == "" && len(fs.positionals) > 0 {
			email = fs.positionals[0]
		}
		if email == "" {
			return usageError("auth reset-password requires --email")
		}
		publicClient := api.NewClient(a.client.BaseURL, "")
		resp, err := publicClient.Request(ctx, "POST", "/auth/password/reset/", nil, map[string]any{"email": email})
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Password reset requested", Human: "Password reset email requested.\n"})

	case "change-password":
		if err := requireToken(a.client); err != nil {
			return err
		}
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		newPassword := fs.String("new-password")
		if !fs.Has("new-password") {
			newPassword = fs.String("password")
		}
		confirm := newPassword
		if fs.Has("confirm-password") {
			confirm = fs.String("confirm-password")
		} else if fs.Has("confirm") {
			confirm = fs.String("confirm")
		}
		if newPassword == "" {
			return usageError("auth change-password requires --new-password")
		}
		resp, err := a.client.Request(ctx, "POST", "/auth/password/change/", nil, map[string]any{
			"new_password1": newPassword,
			"new_password2": confirm,
		})
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Password changed", Human: "Password changed.\n"})
	default:
		return usageError("unknown auth subcommand %q", args[0])
	}
}

func (a *app) authToken(args []string) error {
	if len(args) > 0 && args[0] != "set" {
		return usageError("unknown auth token subcommand %q", args[0])
	}
	if len(args) > 0 && args[0] == "set" {
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		if err := validateFlags(fs, []string{"token"}); err != nil {
			return err
		}
		if len(fs.positionals)+len(fs.values["token"]) > 1 {
			return usageError("auth token set accepts one token")
		}
		token := fs.String("token")
		if token == "" && len(fs.positionals) > 0 {
			token = fs.positionals[0]
		}
		if strings.TrimSpace(token) == "" {
			return usageError("auth token set requires a token")
		}
		if err := a.store.SaveCredentials(config.Credentials{Token: token, BaseURL: savedBaseURL(a.client.BaseURL)}); err != nil {
			return err
		}
		a.client.Token = token
		return a.render(output.Result{Data: map[string]any{"configured": true}, Summary: "Token saved", Human: "Token saved.\n"})
	}

	if strings.TrimSpace(a.client.Token) == "" {
		return errors.New("no Tripsy token configured")
	}
	return a.render(output.Result{
		Data:    map[string]any{"token": a.client.Token},
		Summary: "Token",
		Human:   a.client.Token + "\n",
	})
}

func savedBaseURL(value string) string {
	if strings.TrimSpace(value) == "" || strings.TrimRight(value, "/") == api.DefaultBaseURL {
		return ""
	}
	return strings.TrimRight(value, "/")
}

func (a *app) me(ctx context.Context, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"show"}
	}

	switch args[0] {
	case "show", "get":
		resp, err := a.client.Request(ctx, "GET", "/v1/me", nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: "Current user",
			FormatHuman: func() string {
				return formatObject("Current user", resp.Data, "id", "name", "email", "username", "timezone", "default_currency")
			},
		})
	case "update", "patch":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, meFields)
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("me update requires --set key=value or a supported field flag")
		}
		resp, err := a.client.Request(ctx, "PATCH", "/v1/me", nil, payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: "Profile updated",
			FormatHuman: func() string {
				return formatObject("Updated profile", resp.Data, "id", "name", "email", "username", "timezone", "default_currency")
			},
		})
	default:
		return usageError("unknown me subcommand %q", args[0])
	}
}

func (a *app) deletedTrips(ctx context.Context, fs *flagSet) error {
	resp, err := a.client.RequestAllPages(ctx, "GET", "/v2/trips/", api.TripListQuery(commonListQuery(fs)), nil)
	if err != nil {
		return err
	}
	return a.render(output.Result{Data: resp.Data, Summary: fmt.Sprintf("%d deleted trip IDs across all travel statuses", len(results(resp.Data))), Human: formatObjects("Deleted trip IDs", resp.Data, "id")})
}

func formatTripIndex(entries []any) string {
	if len(entries) == 0 {
		return "No trips.\n"
	}
	var b strings.Builder
	b.WriteString("Trips (including followed trips)\n")
	for _, entry := range entries {
		// Keep all API values on one terminal line.
		text := func(key string) string {
			quoted := strconv.Quote(valueString(entry, key))
			return quoted[1 : len(quoted)-1]
		}
		fmt.Fprintf(&b, "%s  %s", text("id"), text("name"))
		if dated, present := objectMap(entry)["has_dates"].(bool); present {
			if dated {
				fmt.Fprintf(&b, "  %s to %s", firstNonEmpty(text("starts_at"), "?"), firstNonEmpty(text("ends_at"), "?"))
			} else {
				b.WriteString("  Undated")
			}
			if zone := text("timezone"); zone != "" {
				fmt.Fprintf(&b, "  %s", zone)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (a *app) trips(ctx context.Context, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"list"}
	}

	switch args[0] {
	case "index":
		includeDates := len(args) == 2 && args[1] == "--dates"
		if len(args) != 1 && !includeDates {
			return usageError("usage: tripsy trips index [--dates]")
		}
		resp, err := a.client.RequestAllPages(ctx, http.MethodGet, "/v2/trips/", api.TripIndexQuery(includeDates), nil)
		if err != nil {
			return err
		}
		index, err := api.TripIndex(resp.Data, includeDates)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:        index,
			Summary:     fmt.Sprintf("%d trips including followed trips", len(results(index))),
			FormatHuman: func() string { return formatTripIndex(results(index)) },
		})
	case "list", "ls":
		fs, err := parseFlags(args[1:], "deleted", "details")
		if err != nil {
			return err
		}
		if fs.Bool("deleted") {
			return a.deletedTrips(ctx, fs)
		}
		query := api.TripListQuery(commonListQuery(fs))
		resp, err := a.client.RequestAllPages(ctx, "GET", "/v2/trips/", query, nil)
		if err != nil {
			return err
		}
		userID, err := a.currentUserID(ctx)
		if err != nil {
			return err
		}
		api.FilterTripList(resp.Data, userID, true)
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: fmt.Sprintf("%d trips", len(results(resp.Data))),
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: "tripsy trips show <id>"},
				{Action: "activities", Cmd: "tripsy activities list --trip <id>"},
				{Action: "hostings", Cmd: "tripsy hostings list --trip <id>"},
				{Action: "transportations", Cmd: "tripsy transportations list --trip <id>"},
			},
			FormatHuman: func() string {
				return formatTripList("Trips", resp.Data, fs)
			},
		})
	case "following", "friends":
		fs, err := parseFlags(args[1:], "deleted", "details")
		if err != nil {
			return err
		}
		if fs.Bool("deleted") {
			return a.deletedTrips(ctx, fs)
		}
		query := api.TripListQuery(commonListQuery(fs))
		resp, err := a.client.RequestAllPages(ctx, "GET", "/v2/trips/", query, nil)
		if err != nil {
			return err
		}
		userID, err := a.currentUserID(ctx)
		if err != nil {
			return err
		}
		api.FilterTripList(resp.Data, userID, false)
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: fmt.Sprintf("%d following trips", len(results(resp.Data))),
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: "tripsy trips show <id>"},
				{Action: "activities", Cmd: "tripsy activities list --trip <id>"},
				{Action: "hostings", Cmd: "tripsy hostings list --trip <id>"},
				{Action: "transportations", Cmd: "tripsy transportations list --trip <id>"},
			},
			FormatHuman: func() string {
				return formatTripList("Following trips", resp.Data, fs)
			},
		})
	case "show", "get":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "trips show requires a trip id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "GET", "/v1/trips/"+apiPathSegment(id), api.TripDataQuery(nil), nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: "Trip " + id,
			Breadcrumbs: []output.Breadcrumb{
				{Action: "activities", Cmd: "tripsy activities list --trip " + id},
				{Action: "documents", Cmd: "tripsy documents attach --trip " + id + " --url <url> --title <title>"},
			},
			FormatHuman: func() string { return formatFullObject("Trip", resp.Data, tripDetailFields...) },
		})
	case "create", "new":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, tripFields)
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("trips create requires --name or --data")
		}
		if err := validateTripCoverImageURL(payload); err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "POST", "/v1/trips", api.TripDataQuery(nil), payload)
		if err != nil {
			return err
		}
		id := valueString(resp.Data, "id")
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: "Trip created",
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: "tripsy trips show " + firstNonEmpty(id, "<id>")},
			},
			FormatHuman: func() string {
				return formatObject("Created trip", resp.Data, "id", "name", "starts_at", "ends_at", "timezone")
			},
		})
	case "update", "patch":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "trips update requires a trip id")
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, tripFields)
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("trips update requires --set key=value or a supported field flag")
		}
		if err := validateTripCoverImageURL(payload); err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "PATCH", "/v1/trips/"+apiPathSegment(id), api.TripDataQuery(nil), payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Trip updated", FormatHuman: func() string {
			return formatObject("Updated trip", resp.Data, "id", "name", "starts_at", "ends_at", "timezone")
		}})
	case "delete", "rm":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "trips delete requires a trip id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "DELETE", "/v1/trips/"+apiPathSegment(id), api.TripDataQuery(nil), nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: requestData(resp), Summary: "Trip deleted", Human: "Trip deleted.\n"})
	default:
		return usageError("unknown trips subcommand %q", args[0])
	}
}

func validateTripCoverImageURL(payload map[string]any) error {
	value, ok := payload["cover_image_url"]
	if !ok || value == nil {
		return nil
	}
	raw, ok := value.(string)
	if !ok {
		return usageError("cover_image_url must be a string. %s", coverimage.DirectUnsplashGuidance)
	}
	if err := coverimage.ValidateDirectUnsplashURL(raw); err != nil {
		return usageError("%s", err.Error())
	}
	return nil
}

type resourceSpec struct {
	Plural         string
	Singular       string
	ListPath       string
	DetailPath     string
	ReadListPath   string
	ReadDetailPath string
	FilterFlag     string
	FilterParam    string
	Fields         []string
	DetailFields   []string
	Columns        []string
	ListTimezones  []string
	ExcludeData    bool
}

var hostingResource = resourceSpec{
	Plural:         "hostings",
	Singular:       "hosting",
	ListPath:       "/v1/trip/%s/hostings",
	DetailPath:     "/v1/trip/%s/hosting/%s",
	ReadListPath:   "/v2/trip/%s/hostings/",
	ReadDetailPath: "/v2/trip/%s/hosting/%s/",
	Fields:         hostingFields,
	DetailFields:   hostingDetailFields,
	Columns:        []string{"id", "name", "starts_at", "ends_at", "address"},
	ListTimezones:  []string{"timezone"},
	ExcludeData:    true,
}

var activityResource = resourceSpec{
	Plural:         "activities",
	Singular:       "activity",
	ListPath:       "/v1/trip/%s/activities",
	DetailPath:     "/v1/trip/%s/activity/%s",
	ReadListPath:   "/v2/trip/%s/activities/",
	ReadDetailPath: "/v2/trip/%s/activity/%s/",
	FilterFlag:     "activity-type",
	FilterParam:    "activityType",
	Fields:         activityFields,
	DetailFields:   activityDetailFields,
	Columns:        []string{"id", "name", "activity_type", "starts_at", "ends_at"},
	ListTimezones:  []string{"timezone"},
	ExcludeData:    true,
}

var transportationResource = resourceSpec{
	Plural:         "transportations",
	Singular:       "transportation",
	ListPath:       "/v1/trip/%s/transportations",
	DetailPath:     "/v1/trip/%s/transportation/%s",
	ReadListPath:   "/v2/trip/%s/transportations/",
	ReadDetailPath: "/v2/trip/%s/transportation/%s/",
	FilterFlag:     "transportation-type",
	FilterParam:    "transportationType",
	Fields:         transportationFields,
	DetailFields:   transportationDetailFields,
	Columns:        []string{"id", "name", "transportation_type", "departure_at", "arrival_at"},
	ListTimezones:  []string{"departure_timezone", "arrival_timezone"},
	ExcludeData:    true,
}

var expenseResource = resourceSpec{
	Plural:       "expenses",
	Singular:     "expense",
	ListPath:     "/v1/trip/%s/expenses",
	DetailPath:   "/v1/trip/%s/expense/%s",
	Fields:       expenseFields,
	DetailFields: expenseDetailFields,
	Columns:      []string{"id", "title", "date", "price", "currency"},
}

func formatCategoryDetails(items []any, query url.Values) string {
	// Honor field selection even if the API returns a full category.
	fields := strings.Split(api.JoinFields(query["fields"]), ",")
	excluded := strings.Split(api.JoinFields(query["fields!"]), ",")
	var b strings.Builder
	zones := displayZones{}
	for _, item := range items {
		row := objectMap(item)
		category := make(map[string]any, len(customCategoryDetailFields))
		for _, key := range customCategoryDetailFields {
			if (query.Has("fields") && !slices.Contains(fields, key)) || slices.Contains(excluded, key) {
				continue
			}
			value, ok := row[key]
			if !ok || !isDetailScalar(value) {
				continue
			}
			// Category labels are user-controlled. Keep each value on its own line.
			if text, ok := value.(string); ok && strings.ContainsFunc(text, func(r rune) bool { return !strconv.IsPrint(r) }) {
				quoted := strconv.Quote(text)
				value = quoted[1 : len(quoted)-1]
			}
			category[key] = value
		}
		zones.writeFullObject(&b, "Category", category, customCategoryDetailFields)
	}
	return b.String()
}

func (a *app) categories(ctx context.Context, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"list"}
	}

	switch args[0] {
	case "list", "ls":
		fs, err := parseFlags(args[1:], "deleted", "details")
		if err != nil {
			return err
		}
		query := commonListQuery(fs)
		resp, err := a.client.RequestAllPages(ctx, "GET", "/v1/categories", query, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: fmt.Sprintf("%d categories", len(results(resp.Data))),
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: "tripsy categories show <id>"},
				{Action: "create", Cmd: "tripsy categories create --name <name> --slug <slug>"},
			},
			FormatHuman: func() string {
				if items := results(resp.Data); fs.Bool("details") && !fs.Bool("deleted") && len(items) > 0 {
					return formatCategoryDetails(items, query)
				}
				return formatObjects("Categories", resp.Data, "id", "slug", "name", "icon_name", "color")
			},
		})
	case "show", "get":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "categories show requires an id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "GET", "/v1/categories/"+apiPathSegment(id), nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:        resp.Data,
			Summary:     "category " + id,
			FormatHuman: func() string { return formatFullObject("Category", resp.Data, customCategoryDetailFields...) },
		})
	case "create", "new":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, customCategoryFields)
		if err != nil {
			return err
		}
		coercePayloadStrings(payload, customCategoryFields...)
		if len(payload) == 0 {
			return usageError("categories create requires --data or field flags")
		}
		resp, err := a.client.Request(ctx, "POST", "/v1/categories", nil, payload)
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusOK && resp.Data == nil {
			return a.render(output.Result{Summary: "Category already exists", Human: "Category already exists.\n"})
		}
		id := valueString(resp.Data, "id")
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: "Category created",
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: "tripsy categories show " + firstNonEmpty(id, "<id>")},
			},
			FormatHuman: func() string {
				return formatObject("Created category", resp.Data, "id", "slug", "name", "icon_name", "color")
			},
		})
	case "update", "patch", "replace", "put":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "categories update requires an id")
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, customCategoryFields)
		if err != nil {
			return err
		}
		coercePayloadStrings(payload, customCategoryFields...)
		if len(payload) == 0 {
			return usageError("categories update requires --set key=value or field flags")
		}
		method := "PATCH"
		if args[0] == "replace" || args[0] == "put" {
			method = "PUT"
		}
		resp, err := a.client.Request(ctx, method, "/v1/categories/"+apiPathSegment(id), nil, payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Category updated", FormatHuman: func() string {
			return formatObject("Updated category", resp.Data, "id", "slug", "name", "icon_name", "color")
		}})
	case "delete", "rm":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "categories delete requires an id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "DELETE", "/v1/categories/"+apiPathSegment(id), nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: requestData(resp), Summary: "Category deleted", Human: "Category deleted.\n"})
	default:
		return usageError("unknown categories subcommand %q", args[0])
	}
}

func (a *app) resource(ctx context.Context, spec resourceSpec, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"list"}
	}

	switch args[0] {
	case "list", "ls":
		fs, err := parseFlags(args[1:], "deleted", "details")
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("%s list requires --trip", spec.Plural)
		}
		query := commonListQuery(fs)
		if value := fs.String(spec.FilterFlag); value != "" || (spec.FilterFlag == "transportation-type" && fs.Has(spec.FilterFlag)) {
			query.Set(spec.FilterParam, value)
		}
		query = spec.readResponseQuery(query)
		// Terminal tables only need the displayed columns and the zones for local times.
		human := a.out.IsTerminal && !a.out.JSON && !a.out.Quiet
		details := fs.Bool("details") && !fs.Bool("deleted")
		explicitFields := fs.Has("fields") || fs.Has("fields-exclude") || fs.Has("without-fields")
		if human && !details && len(spec.ListTimezones) > 0 && !query.Has("deleted") && !explicitFields {
			query.Set("fields", api.JoinFields(slices.Concat(spec.Columns, spec.ListTimezones)))
		}
		resp, err := a.client.RequestAllPages(ctx, "GET", spec.formatReadListPath(apiPathSegment(tripID)), query, nil)
		if err != nil {
			return err
		}
		createArgs := "--name <name>"
		switch spec.Singular {
		case "expense":
			createArgs = "--title <title> --price <price> --currency <currency> --date <YYYY-MM-DD>"
		case "activity":
			createArgs += " --latitude <latitude> --longitude <longitude>"
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: fmt.Sprintf("%d %s", len(results(resp.Data)), spec.Plural),
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: fmt.Sprintf("tripsy %s show --trip %s <id>", spec.Plural, tripID)},
				{Action: "create", Cmd: fmt.Sprintf("tripsy %s create --trip %s %s", spec.Plural, tripID, createArgs)},
			},
			FormatHuman: func() string {
				items := results(resp.Data)
				if !details || len(items) == 0 {
					return formatObjects(title(spec.Plural), resp.Data, spec.Columns...)
				}
				var b strings.Builder
				zones := displayZones{}
				heading := title(spec.Singular)
				for _, item := range items {
					zones.writeFullObject(&b, heading, item, spec.DetailFields)
				}
				return b.String()
			},
		})
	case "show", "get":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("%s show requires --trip", spec.Plural)
		}
		id, err := positionalID(fs, fmt.Sprintf("%s show requires an id", spec.Plural))
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "GET", spec.formatReadDetailPath(apiPathSegment(tripID), apiPathSegment(id)), spec.readResponseQuery(nil), nil)
		if err != nil {
			return err
		}
		if spec.Singular == "expense" {
			return a.render(output.Result{Data: resp.Data, Summary: "expense " + id, Human: formatFullObject("Expense", resp.Data, spec.DetailFields...)})
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: spec.Singular + " " + id,
			Breadcrumbs: []output.Breadcrumb{
				{Action: "attach-document", Cmd: fmt.Sprintf("tripsy documents attach --trip %s --parent %s:%s --url <url> --title <title>", tripID, spec.Singular, id)},
			},
			FormatHuman: func() string { return formatFullObject(title(spec.Singular), resp.Data, spec.DetailFields...) },
		})
	case "create", "new":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("%s create requires --trip", spec.Plural)
		}
		payload, err := buildPayload(fs, spec.Fields, "trip", "in")
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("%s create requires --data or field flags", spec.Plural)
		}
		if fs.Bool("strict") && spec.Singular == "activity" {
			if err := api.ValidateActivityCoordinates(payload); err != nil {
				return usageError("%s", err)
			}
		}
		resp, err := a.client.Request(ctx, "POST", fmt.Sprintf(spec.ListPath, apiPathSegment(tripID)), spec.responseQuery(nil), payload)
		if err != nil {
			return err
		}
		id := valueString(resp.Data, "id")
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: title(spec.Singular) + " created",
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: fmt.Sprintf("tripsy %s show --trip %s %s", spec.Plural, tripID, firstNonEmpty(id, "<id>"))},
			},
			FormatHuman: func() string {
				return formatObject("Created "+spec.Singular, resp.Data, "id", "name", "title", "starts_at", "ends_at", "departure_at", "arrival_at", "price", "currency")
			},
		})
	case "update", "patch":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("%s update requires --trip", spec.Plural)
		}
		id, err := positionalID(fs, fmt.Sprintf("%s update requires an id", spec.Plural))
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, append(spec.Fields, "update_trip"), "trip", "in")
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("%s update requires --set key=value or field flags", spec.Plural)
		}
		resp, err := a.client.Request(ctx, "PATCH", fmt.Sprintf(spec.DetailPath, apiPathSegment(tripID), apiPathSegment(id)), spec.responseQuery(nil), payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: title(spec.Singular) + " updated", FormatHuman: func() string {
			return formatObject("Updated "+spec.Singular, resp.Data, "id", "name", "title", "starts_at", "ends_at", "departure_at", "arrival_at", "price", "currency")
		}})
	case "delete", "rm":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("%s delete requires --trip", spec.Plural)
		}
		id, err := positionalID(fs, fmt.Sprintf("%s delete requires an id", spec.Plural))
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "DELETE", fmt.Sprintf(spec.DetailPath, apiPathSegment(tripID), apiPathSegment(id)), spec.responseQuery(nil), nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: requestData(resp), Summary: title(spec.Singular) + " deleted", Human: title(spec.Singular) + " deleted.\n"})
	default:
		return usageError("unknown %s subcommand %q", spec.Plural, args[0])
	}
}

func (spec resourceSpec) responseQuery(query url.Values) url.Values {
	if !spec.ExcludeData {
		return query
	}
	return api.TripDataQuery(query)
}

func (spec resourceSpec) readResponseQuery(query url.Values) url.Values {
	if spec.ReadListPath != "" || spec.ReadDetailPath != "" {
		return query
	}
	return spec.responseQuery(query)
}

func (spec resourceSpec) formatReadListPath(tripID string) string {
	path := firstNonEmpty(spec.ReadListPath, spec.ListPath)
	return fmt.Sprintf(path, tripID)
}

func (spec resourceSpec) formatReadDetailPath(tripID, id string) string {
	path := firstNonEmpty(spec.ReadDetailPath, spec.DetailPath)
	return fmt.Sprintf(path, tripID, id)
}

func positionalID(fs *flagSet, message string) (string, error) {
	if fs.Bool("strict") && len(fs.positionals) > 1 {
		return "", usageError("expected exactly one id")
	}
	if len(fs.positionals) == 0 || strings.TrimSpace(fs.positionals[0]) == "" {
		return "", usageError("%s", message)
	}
	return fs.positionals[0], nil
}

func (a *app) emails(ctx context.Context, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"list"}
	}

	switch args[0] {
	case "list", "ls":
		resp, err := a.client.RequestAllPages(ctx, "GET", "/v1/emails", nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: fmt.Sprintf("%d emails", len(results(resp.Data))), FormatHuman: func() string { return formatObjects("Emails", resp.Data, "id", "email", "verified") }})
	case "add":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		email := fs.String("email")
		if email == "" && len(fs.positionals) > 0 {
			email = fs.positionals[0]
		}
		if email == "" {
			return usageError("emails add requires --email")
		}
		resp, err := a.client.Request(ctx, "POST", "/v1/emails/add", nil, map[string]any{"email": email})
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Email added", Human: "Email added; check your inbox for verification.\n"})
	case "delete", "rm":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "emails delete requires an email id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "DELETE", "/v1/emails/"+apiPathSegment(id), nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Email deleted", Human: "Email deleted.\n"})
	default:
		return usageError("unknown emails subcommand %q", args[0])
	}
}

// Show the list's previews without fetching original messages and their files.
// Email content is untrusted. Escape terminal controls and skip nested values.
func formatInboxDetails(items []any) string {
	if len(items) == 0 {
		return "No inbox.\n"
	}
	var b strings.Builder
	for _, item := range items {
		email := objectMap(item)
		b.WriteString("Inbox email\n")
		for _, field := range []string{"id", "date", "subject", "body_preview", "attachments_count"} {
			switch v := email[field].(type) {
			case string:
				quoted := strconv.Quote(v)
				fmt.Fprintf(&b, "  %s: %s\n", field, quoted[1:len(quoted)-1])
			case json.Number:
				fmt.Fprintf(&b, "  %s: %s\n", field, v)
			}
		}
	}
	return b.String()
}

func (a *app) inbox(ctx context.Context, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		args = []string{"list"}
	}

	switch args[0] {
	case "list", "ls":
		fs, err := parseFlags(args[1:], "details")
		if err != nil {
			return err
		}
		resp, err := a.client.RequestAllPages(ctx, "GET", "/v1/automation/emails", nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{
			Data:    resp.Data,
			Summary: fmt.Sprintf("%d inbox emails", len(results(resp.Data))),
			Breadcrumbs: []output.Breadcrumb{
				{Action: "show", Cmd: "tripsy inbox show <id>"},
				{Action: "move", Cmd: "tripsy inbox update <id> --trip-id <trip-id>"},
			},
			FormatHuman: func() string {
				if fs.Bool("details") {
					return formatInboxDetails(results(resp.Data))
				}
				return formatObjects("Inbox", resp.Data, "id", "date", "subject", "attachments_count")
			},
		})
	case "show", "get":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "inbox show requires an email id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "GET", "/v1/automation/emails/"+apiPathSegment(id), nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Inbox email " + id, FormatHuman: func() string {
			return formatObject("Inbox email", resp.Data, "id", "date", "subject", "body_preview", "attachments_count")
		}})
	case "update", "move", "patch":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "inbox update requires an email id")
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, []string{"subject", "trip_id", "activity_id", "hosting_id", "transportation_id"})
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("inbox update requires --subject or a move target flag")
		}
		resp, err := a.client.Request(ctx, "PATCH", "/v1/automation/emails/"+apiPathSegment(id), nil, payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: requestData(resp), Summary: "Inbox email updated", Human: "Inbox email updated.\n"})
	case "delete", "rm":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "inbox delete requires an email id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "DELETE", "/v1/automation/emails/"+apiPathSegment(id), nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Inbox email deleted", Human: "Inbox email deleted.\n"})
	default:
		return usageError("unknown inbox subcommand %q", args[0])
	}
}

func (a *app) documents(ctx context.Context, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 {
		return usageError("documents requires a subcommand: list, show, get, update, attach, upload, delete")
	}

	switch args[0] {
	case "list", "ls", "show":
		return a.attachmentRead(ctx, "documents", args)
	case "get", "download-url":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "documents get requires a document id")
		if err != nil {
			return err
		}
		resp, err := a.client.Request(ctx, "GET", "/v1/documents/"+apiPathSegment(id)+"/get", nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Document URL", FormatHuman: func() string {
			return formatObject("Document URL", resp.Data, "title", "file_type", "download_url", "expires_at")
		}})
	case "update", "move", "patch":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "documents update requires a document id")
		if err != nil {
			return err
		}
		payload, err := buildPayload(fs, []string{"title", "trip_id", "activity_id", "hosting_id", "transportation_id"})
		if err != nil {
			return err
		}
		if len(payload) == 0 {
			return usageError("documents update requires --title or a move target flag")
		}
		resp, err := a.client.Request(ctx, "PATCH", "/v1/documents/"+apiPathSegment(id), nil, payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: requestData(resp), Summary: "Document updated", Human: "Document updated.\n"})
	case "attach", "add":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("documents attach requires --trip")
		}
		parentType, parentID, err := parentFromFlags(fs, tripID)
		if err != nil {
			return err
		}
		if file := fs.String("receipt-file"); file != "" {
			if err := validateFlags(fs, []string{"trip", "in", "parent", "receipt-file"}); err != nil {
				return err
			}
			path := documentAttachPath(tripID, parentType, parentID)
			payload, err := loadReceipt(file, a.client.BaseURL, path)
			if err != nil {
				return err
			}
			resp, err := a.client.Request(ctx, "POST", path, nil, payload)
			if err != nil {
				return err
			}
			return a.render(output.Result{Data: resp.Data, Summary: "Document attached", Human: "Document attached. Remove the temporary receipt file.\n"})
		}
		payload, err := buildPayload(fs, documentFields, "trip", "in", "parent")
		if err != nil {
			return err
		}
		if payload["url"] == nil {
			return usageError("documents attach requires --url")
		}
		if payload["file_type"] == nil {
			payload["file_type"] = "url"
		}
		resp, err := a.client.Request(ctx, "POST", documentAttachPath(tripID, parentType, parentID), nil, payload)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Document attached", FormatHuman: func() string { return formatObject("Attached document", resp.Data, "id", "title", "file_type", "url") }})
	case "upload":
		return a.uploadDocument(ctx, args[1:])
	case "delete", "rm":
		fs, err := parseFlags(args[1:])
		if err != nil {
			return err
		}
		tripID := fs.TripID()
		if tripID == "" {
			return usageError("documents delete requires --trip")
		}
		parentType, parentID, err := parentFromFlags(fs, tripID)
		if err != nil {
			return err
		}
		id, err := positionalID(fs, "documents delete requires a document id")
		if err != nil {
			return err
		}
		path := documentAttachPath(tripID, parentType, parentID) + "/" + apiPathSegment(id)
		resp, err := a.client.Request(ctx, "DELETE", path, nil, nil)
		if err != nil {
			return err
		}
		return a.render(output.Result{Data: requestData(resp), Summary: "Document deleted", Human: "Document deleted.\n"})
	default:
		return usageError("unknown documents subcommand %q", args[0])
	}
}

func (a *app) uploadDocument(ctx context.Context, args []string) error {
	fs, err := parseFlags(args)
	if err != nil {
		return err
	}
	if err := validateFlags(fs, []string{"trip", "in", "parent", "file-type", "content-type", "filename", "title", "description", "receipt-file"}); err != nil {
		return err
	}
	if len(fs.positionals) != 1 {
		return usageError("documents upload requires a file path")
	}
	filePath := fs.positionals[0]
	tripID := fs.TripID()
	if tripID == "" {
		return usageError("documents upload requires --trip")
	}
	parentType, parentID, err := parentFromFlags(fs, tripID)
	if err != nil {
		return err
	}

	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 100<<20 {
		return usageError("documents upload requires a regular file between 1 byte and 100 MiB")
	}

	contentType := firstNonEmpty(fs.String("file-type"), fs.String("content-type"), mime.TypeByExtension(filepath.Ext(filePath)), "application/octet-stream")
	filename := firstNonEmpty(fs.String("filename"), filepath.Base(filePath))
	uploadPayload := map[string]any{
		"purpose":        "document",
		"parent_type":    parentType,
		"parent_id":      parseValue(parentID),
		"filename":       filename,
		"content_type":   contentType,
		"content_length": info.Size(),
	}
	uploadResp, err := a.client.Request(ctx, "POST", "/v1/storage/uploads", nil, uploadPayload)
	if err != nil {
		return err
	}
	uploadInfo := objectMap(uploadResp.Data)
	uploadURL, _ := uploadInfo["upload_url"].(string)
	bucket, _ := uploadInfo["bucket"].(string)
	key, _ := uploadInfo["object_key"].(string)
	receipt, _ := uploadInfo["upload_token"].(string)
	if uploadInfo["visibility"] != "private" || uploadInfo["method"] != "PUT" || strings.TrimSpace(receipt) == "" || strings.TrimSpace(key) == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "://") {
		return errors.New("invalid private document upload receipt")
	}
	headers := mapString(uploadInfo["headers"])
	if err := a.client.UploadFile(ctx, uploadURL, bucket, headers, filePath); err != nil {
		return err
	}

	title := firstNonEmpty(fs.String("title"), filename)
	attachPayload := map[string]any{
		"url":          uploadInfo["object_key"],
		"upload_token": uploadInfo["upload_token"],
		"file_type":    contentType,
		"title":        title,
		"description":  fs.String("description"),
	}
	path := documentAttachPath(tripID, parentType, parentID)
	attachResp, err := a.client.Request(ctx, "POST", path, nil, attachPayload)
	if err != nil {
		if file := fs.String("receipt-file"); file != "" {
			if saveErr := saveReceipt(file, a.client.BaseURL, path, attachPayload); saveErr != nil {
				return fmt.Errorf("file uploaded but attachment failed and receipt could not be saved: %w", saveErr)
			}
			return errors.New("file uploaded but attachment failed. Check the destination before retrying documents attach with the same parent and --receipt-file")
		}
		return fmt.Errorf("file uploaded but attachment failed: %w", err)
	}
	return a.render(output.Result{Data: attachResp.Data, Summary: "Document uploaded", FormatHuman: func() string {
		return formatObject("Uploaded document", attachResp.Data, "id", "title", "file_type", "url")
	}})
}

func (a *app) uploads(ctx context.Context, args []string) error {
	if len(args) == 0 {
		args = []string{"create"}
	}
	if args[0] != "create" {
		return usageError("uploads only supports the create subcommand")
	}
	fs, err := parseFlags(args[1:])
	if err != nil {
		return err
	}
	payload, err := buildPayload(fs, []string{"purpose", "filename", "content_type", "visibility", "content_length", "parent_type", "parent_id"})
	if err != nil {
		return err
	}
	if payload["purpose"] == nil || payload["filename"] == nil || payload["content_type"] == nil {
		return usageError("uploads create requires --purpose, --filename, and --content-type")
	}
	if payload["purpose"] == "document" {
		if err := requireToken(a.client); err != nil {
			return err
		}
	}
	resp, err := a.client.Request(ctx, "POST", "/v1/storage/uploads", nil, payload)
	if err != nil {
		return err
	}
	return a.render(output.Result{Data: resp.Data, Summary: "Upload URL created", FormatHuman: func() string {
		return formatObject("Upload URL", resp.Data, "upload_url", "method", "object_key", "public_url", "expires_at")
	}})
}

func (a *app) rawRequest(ctx context.Context, args []string) error {
	fs, err := parseFlags(args)
	if err != nil {
		return err
	}
	if err := validateFlags(fs, []string{"query", "data", "set", "strict"}); err != nil {
		return err
	}
	if len(fs.positionals) != 2 {
		return usageError("request requires METHOD and PATH")
	}
	method := strings.ToUpper(fs.positionals[0])
	path := fs.positionals[1]
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return usageError("request path must be a Tripsy API path beginning with /")
	}
	query := url.Values{}
	for _, pair := range fs.All("query") {
		key, value, ok := strings.Cut(pair, "=")
		if !ok {
			return usageError("--query must use key=value")
		}
		query.Add(key, value)
	}
	var body any
	if fs.Has("set") {
		body, err = payloadFromFlags(fs, nil)
		if err != nil {
			return err
		}
	} else if fs.Has("data") {
		raw := []byte(fs.String("data"))
		if !json.Valid(raw) {
			return usageError("--data must be JSON")
		}
		body = raw
	}
	resp, err := a.client.Request(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	return a.render(output.Result{Data: resp.Data, Summary: fmt.Sprintf("HTTP %d", resp.StatusCode), FormatHuman: func() string { return output.Pretty(resp.Data) + "\n" }})
}

func (a *app) doctor(ctx context.Context, args []string) error {
	fs, err := parseFlags(args, "verbose")
	if err != nil {
		return err
	}
	data := map[string]any{
		"api_base":         a.client.BaseURL,
		"auth_backend":     a.store.AuthBackendName(),
		"config_dir":       a.store.Dir,
		"credentials_path": a.store.CredentialsPath(),
		"has_token":        strings.TrimSpace(a.client.Token) != "",
	}
	if strings.TrimSpace(a.client.Token) != "" {
		resp, err := a.client.Request(ctx, "GET", "/v1/me", nil, nil)
		if err != nil {
			data["api_check"] = userFacingError(err)
		} else {
			data["api_check"] = "ok"
			if fs.Bool("verbose") {
				data["me"] = resp.Data
			}
		}
	}
	return a.render(output.Result{
		Data:    data,
		Summary: "Doctor complete",
		Human:   doctorHuman(data),
	})
}

func parentFromFlags(fs *flagSet, tripID string) (string, string, error) {
	parent := fs.String("parent")
	if parent == "" {
		return "trip", tripID, nil
	}
	parentType, parentID, ok := strings.Cut(parent, ":")
	if !ok || parentType == "" || parentID == "" {
		return "", "", usageError("--parent must use type:id, for example trip:42 or activity:202")
	}
	switch parentType {
	case "trip", "activity", "hosting", "transportation":
		if parentType == "trip" && parentID != tripID {
			return "", "", usageError("trip parent must match --trip")
		}
		return parentType, parentID, nil
	default:
		return "", "", usageError("unsupported document parent type %q", parentType)
	}
}

func (a *app) attachmentRead(ctx context.Context, resource string, args []string) error {
	if err := requireToken(a.client); err != nil {
		return err
	}
	if len(args) == 0 || (args[0] != "list" && args[0] != "ls" && args[0] != "show") {
		return usageError("use list or show with --trip")
	}
	fs, err := parseFlags(args[1:], "summary-only")
	if err != nil {
		return err
	}
	human := a.out.IsTerminal && !a.out.JSON && !a.out.Quiet
	summaryOnly := fs.Has("summary-only")
	if !summaryOnly && slices.Contains(args[1:], "--summary-only") {
		return usageError("missing option value before --summary-only")
	}
	if summaryOnly {
		if resource != "emails" || args[0] == "show" {
			return usageError("--summary-only is available only for booking-emails list")
		}
		if len(fs.values["summary-only"]) != 1 || fs.String("summary-only") != "true" {
			return usageError("use --summary-only once without a value")
		}
		if human {
			return usageError("use --summary-only with --json, --quiet or redirected output")
		}
	}
	for flag := range fs.values {
		if flag == "summary-only" || (flag == "updated-since" && args[0] != "show") {
			continue
		}
		if flag != "trip" && flag != "in" && flag != "parent" {
			return usageError("unsupported flag --%s", flag)
		}
	}
	tripID := fs.TripID()
	if tripID == "" {
		return usageError("--trip is required")
	}
	parent, id, err := parentFromFlags(fs, tripID)
	if err != nil {
		return err
	}
	path := attachmentPath("v2", tripID, parent, id, resource)
	if args[0] == "show" {
		if len(fs.positionals) != 1 || strings.TrimSpace(fs.positionals[0]) == "" {
			return usageError("show requires one attachment id")
		}
		resp, err := a.client.Request(ctx, "GET", path+"/"+apiPathSegment(fs.positionals[0]), nil, nil)
		if err != nil {
			return err
		}
		if resource == "emails" && a.out.IsTerminal && !a.out.JSON && !a.out.Quiet {
			return writeBookingEmail(a.stdout, resp.Data)
		}
		return a.render(output.Result{Data: resp.Data, Summary: "Attached " + strings.TrimSuffix(resource, "s")})
	}
	if len(fs.positionals) != 0 {
		return usageError("list takes no attachment id")
	}
	var since *string
	if values := fs.All("updated-since"); len(values) > 1 {
		return usageError("supply --updated-since only once")
	} else if len(values) == 1 {
		since = &values[0]
	}
	query, ok := api.AttachmentListQuery(since)
	if !ok {
		return usageError("--updated-since requires an RFC3339 timestamp with a timezone")
	}
	client := a.client
	if resource == "emails" && (human || summaryOnly) {
		client = client.WithBookingEmailMetadataOnly()
	}
	resp, err := client.RequestAllPages(ctx, "GET", path, query, nil)
	if err != nil {
		return err
	}
	items := results(resp.Data)
	if summaryOnly {
		resp.Data, err = bookingEmailSummaries(items)
		if err != nil {
			return err
		}
	}
	result := output.Result{Data: resp.Data, Summary: fmt.Sprintf("%d attached %s", len(items), resource)}
	switch resource {
	case "emails":
		result.FormatHuman = func() string { return formatBookingEmails(items) }
	case "documents":
		result.FormatHuman = func() string { return formatDocumentList(items, parent, id) }
	}
	return a.render(result)
}

func documentAttachPath(tripID, parentType, parentID string) string {
	return attachmentPath("v1", tripID, parentType, parentID, "documents")
}

func attachmentPath(version, tripID, parentType, parentID, resource string) string {
	base := "/" + version + "/trip/" + apiPathSegment(tripID)
	if parentType != "trip" {
		base += "/" + parentType + "/" + apiPathSegment(parentID)
	}
	return base + "/" + resource
}

func mapString(value any) map[string]string {
	result := map[string]string{}
	object, ok := value.(map[string]any)
	if !ok {
		return result
	}
	for key, item := range object {
		result[key] = fmt.Sprint(item)
	}
	return result
}

func doctorHuman(data map[string]any) string {
	var b strings.Builder
	b.WriteString("Tripsy CLI doctor\n")
	for _, key := range []string{"api_base", "auth_backend", "config_dir", "credentials_path", "has_token", "api_check"} {
		if value, ok := data[key]; ok {
			b.WriteString("  ")
			b.WriteString(key)
			b.WriteString(": ")
			b.WriteString(fmt.Sprint(value))
			b.WriteString("\n")
		}
	}
	return b.String()
}

func title(value string) string {
	if value == "" {
		return ""
	}
	return strings.ToUpper(value[:1]) + value[1:]
}

var meFields = []string{
	"photo_url",
	"username",
	"email",
	"name",
	"language",
	"calendar_emojis",
	"calendar_hidden_categories",
	"calendar_lodgings_all_day",
	"calendar_trips_all_day",
	"timezone",
	"default_currency",
	"store_currency",
	"asa_campaign_name",
	"asa_keyword_name",
	"asa_store_country",
	"notifications_flights_general_enabled",
	"notifications_flights_departure_and_arrival",
	"notifications_collaborators_new_activities_enabled",
}

var tripFields = []string{
	"internal_identifier",
	"name",
	"timezone",
	"hidden",
	"description",
	"starts_at",
	"ends_at",
	"cover_gradient",
	"cover_image_url",
	"has_dates",
	"number_of_days",
	"guest_invites",
}

var tripDetailFields = append([]string{"id"}, append(
	tripFields,
	"collaborators_count",
	"owner",
	"collaborators",
	"documents",
	"guests",
)...)

var hostingFields = []string{
	"internal_identifier",
	"hidden",
	"starts_at",
	"ends_at",
	"timezone",
	"name",
	"description",
	"address",
	"longitude",
	"latitude",
	"phone",
	"apple_maps_id",
	"room_type",
	"room_number",
	"website",
	"notes",
	"provider_location_url",
	"provider_document",
	"provider_reservation_code",
	"provider_reservation_description",
	"google_places_id",
	"price",
	"currency",
	"assigned_users",
}

var hostingDetailFields = append([]string{
	"id",
	"owner",
	"trip",
}, append(
	hostingFields,
	"emails",
	"documents",
	"created_at",
	"updated_at",
)...)

var activityFields = []string{
	"internal_identifier",
	"hidden",
	"activity_type",
	"period",
	"starts_at",
	"ends_at",
	"all_day",
	"name",
	"description",
	"phone",
	"website",
	"checked",
	"address",
	"longitude",
	"latitude",
	"notes",
	"apple_maps_id",
	"timezone",
	"provider_location_url",
	"provider_document",
	"provider_reservation_code",
	"provider_reservation_description",
	"google_places_id",
	"price",
	"currency",
	"assigned_users",
}

var activityDetailFields = append([]string{
	"id",
	"owner",
	"trip",
}, append(
	activityFields,
	"documents",
	"emails",
	"created_at",
	"updated_at",
)...)

var transportationFields = []string{
	"internal_identifier",
	"hidden",
	"name",
	"description",
	"notes",
	"transportation_type",
	"phone",
	"website",
	"departure_description",
	"departure_at",
	"departure_timezone",
	"departure_address",
	"departure_longitude",
	"departure_latitude",
	"arrival_description",
	"arrival_at",
	"arrival_timezone",
	"arrival_address",
	"arrival_longitude",
	"arrival_latitude",
	"company",
	"seat_number",
	"seat_class",
	"transport_number",
	"actual_transport_number",
	"coach_number",
	"vehicle_description",
	"departure_terminal",
	"departure_gate",
	"arrival_terminal",
	"arrival_gate",
	"arrival_bags",
	"flight_aware_identifier",
	"automatic_updates",
	"provider_url",
	"provider_document",
	"provider_reservation_code",
	"provider_reservation_description",
	"distance_meters",
	"price",
	"currency",
	"assigned_users",
	"departure_apple_maps_id",
	"arrival_apple_maps_id",
}

var transportationDetailFields = append([]string{
	"id",
	"owner",
	"trip",
}, append(
	transportationFields,
	"documents",
	"emails",
	"created_at",
	"updated_at",
)...)

var expenseFields = []string{
	"title",
	"date",
	"price",
	"currency",
}

var expenseDetailFields = append([]string{"id"}, append(
	expenseFields,
	"owner",
	"trip",
)...)

var customCategoryFields = []string{
	"name",
	"slug",
	"icon_name",
	"color",
}

var customCategoryDetailFields = append([]string{
	"id",
	"owner",
}, customCategoryFields...)

var documentFields = []string{
	"url",
	"upload_token",
	"thumb_url",
	"favicon_url",
	"file_type",
	"title",
	"description",
}

type commandSpec struct {
	Name        string   `json:"name"`
	Usage       string   `json:"usage"`
	Summary     string   `json:"summary"`
	Subcommands []string `json:"subcommands,omitempty"`
	Examples    []string `json:"examples,omitempty"`
	Gotchas     []string `json:"gotchas,omitempty"`
}

func commandCatalog() []commandSpec {
	return []commandSpec{
		{
			Name:        "auth",
			Usage:       "tripsy auth <login|logout|status|token|reset-password|change-password>",
			Summary:     "Authenticate with Tripsy and manage the stored API token.",
			Subcommands: []string{"login", "logout", "status", "token", "reset-password", "change-password"},
			Examples: []string{
				"tripsy auth login --username you@example.com",
				"tripsy auth token set YOUR_TOKEN",
				"tripsy auth status",
			},
		},
		{
			Name:        "me",
			Usage:       "tripsy me <show|update>",
			Summary:     "Read or update the current Tripsy profile.",
			Subcommands: []string{"show", "update"},
			Examples: []string{
				"tripsy me show",
				"tripsy me update --name 'Updated Name' --timezone America/Sao_Paulo",
			},
		},
		{
			Name:        "trips",
			Usage:       "tripsy trips <index|list|following|show|create|update|delete>",
			Summary:     "Find trip IDs, list travelling or followed trips, create, inspect, update, and soft-delete trips.",
			Subcommands: []string{"index", "list", "following", "show", "create", "update", "delete"},
			Examples: []string{
				"tripsy trips index",
				"tripsy trips index --dates",
				"tripsy trips list",
				"tripsy trips following",
				"tripsy trips list --details",
				"tripsy trips following --details --fields name,description",
				"tripsy trips list --deleted",
				"tripsy trips create --name Italy --starts-at 2026-06-01 --ends-at 2026-06-15 --timezone Europe/Rome --cover-image-url 'https://images.unsplash.com/photo-1529260830199-42c24126f198?ixlib=rb-4.1.0'",
				"tripsy trips update 42 --description 'Summer vacation'",
			},
			Gotchas: []string{
				"Use trips index for IDs and names across all accessible active trips, including followed trips. Add --dates for trip dates and timezone. Use list or following for travel status.",
				"Use a real direct images.unsplash.com/photo-<numeric timestamp>-<asset hash> URL copied from an image result for cover_image_url; do not use an unsplash.com/photos page URL or short IDs such as photo-nWdsya5_Yms.",
				"Trip lists and itinerary subresource reads use the lean v2 API and combine paginated results; individual trip detail reads use v1.",
			},
		},
		resourceCommandSpec("hostings", "hosting", "Hotel and lodging plans", "tripsy hostings create --trip 42 --name 'Hotel Eden' --starts-at 2026-06-01T14:00:00Z"),
		resourceCommandSpec("activities", "activity", "Scheduled or unscheduled trip activities", "tripsy activities create --trip 42 --name 'Colosseum Tour' --activity-type tour --latitude 41.8902 --longitude 12.4922"),
		resourceCommandSpec("transportations", "transportation", "Flights, trains, cars, and other transport", "tripsy transportations create --trip 42 --name 'Flight to Rome' --transportation-type airplane"),
		resourceCommandSpec("expenses", "expense", "Trip expenses", "tripsy expenses create --trip 42 --title Dinner --price 78.5 --currency EUR --date 2026-06-03"),
		{
			Name:        "categories",
			Usage:       "tripsy categories <list|show|create|update|replace|delete>",
			Summary:     "Manage custom activity categories visible to the authenticated user.",
			Subcommands: []string{"list", "show", "create", "update", "replace", "delete"},
			Examples: []string{
				"tripsy categories list",
				"tripsy categories list --details",
				"tripsy categories create --name 'Golf Clubs' --slug golf-clubs --icon-name golf --color AABBCC",
				"tripsy categories update 12 --color 112233",
			},
			Gotchas: []string{"Custom category slugs can be used as activity_type values on activity endpoints."},
		},
		{
			Name:    "collaborators",
			Usage:   "tripsy collaborators <list|invite|update|delete> --trip <trip-id>",
			Summary: "List, invite, remove, and update trip guests and travel status.",
			Examples: []string{
				"tripsy collaborators list --trip 42",
				"tripsy collaborators invite --trip 42 --email guest@example.com --read-only true",
				"tripsy collaborators update 7 --trip 42 --can-edit false",
				"tripsy collaborators update me --trip 42 --is-travelling false",
				"tripsy collaborators delete 7 --trip 42",
			},
			Subcommands: []string{"list", "invite", "update", "delete"},
			Gotchas: []string{
				"Use user ids from collaborators, not favorite or invitation record ids. update accepts me for the current user.",
				"Permission flags require true or false. --data and --set contain permission fields only. Invitations use read_only; updates use can_edit.",
				"Change your own is_travelling or receive_notifications one field at a time. Broader changes require guest-management permission.",
				"guest_invites is processed only on trip creation. Use collaborators invite for existing trips; success does not guarantee a guest was added.",
			},
		},
		{
			Name:        "guests",
			Usage:       "tripsy guests favorites [list]",
			Summary:     "List account favorite guests and pending outgoing favorite invitations.",
			Subcommands: []string{"favorites"},
			Examples:    []string{"tripsy guests favorites"},
			Gotchas:     []string{"pending distinguishes invitations from confirmed favorites. favorite_user.id is the user id; the top-level id is a favorite or invitation record id."},
		},
		{
			Name:        "emails",
			Usage:       "tripsy emails <list|add|delete>",
			Summary:     "Manage alternative email addresses.",
			Subcommands: []string{"list", "add", "delete"},
			Examples:    []string{"tripsy emails add work@example.com"},
		},
		{
			Name:        "booking-emails",
			Usage:       "tripsy booking-emails <list|show> --trip ID [--parent type:id]",
			Summary:     "Read booking emails attached to a trip or itinerary item. Use list --summary-only --json for metadata.",
			Subcommands: []string{"list", "show"},
			Examples:    []string{"tripsy booking-emails list --trip 42 --updated-since 2026-06-07T00:00:00Z", "tripsy booking-emails show 55 --trip 42 --parent activity:9"},
		},
		{
			Name:        "inbox",
			Usage:       "tripsy inbox <list|show|update|delete>",
			Summary:     "Review automation emails that still need manual handling.",
			Subcommands: []string{"list", "show", "update", "delete"},
			Examples:    []string{"tripsy inbox list --details", "tripsy inbox update 55 --trip-id 42", "tripsy inbox update 55 --subject 'Renamed itinerary email'"},
		},
		{
			Name:        "documents",
			Usage:       "tripsy documents <list|show|get|update|attach|upload|delete>",
			Summary:     "Get download URLs, move documents, attach links, and upload files.",
			Subcommands: []string{"list", "show", "get", "update", "attach", "upload", "delete"},
			Examples: []string{
				"tripsy documents list --trip 42 --updated-since 2026-06-07T00:00:00Z",
				"tripsy documents get 280258",
				"tripsy documents attach --trip 42 --url https://tripsy.app --title Tripsy",
				"tripsy documents upload boarding-pass.pdf --trip 42 --parent transportation:303",
			},
			Gotchas: []string{"For uploaded private files, the CLI creates a signed upload, PUTs bytes to S3, then attaches the returned object_key."},
		},
		{
			Name:        "uploads",
			Usage:       "tripsy uploads create --purpose <document|profile_photo|trip_cover> --filename <name> --content-type <mime>",
			Summary:     "Create a raw backend-signed S3 upload URL.",
			Subcommands: []string{"create"},
			Examples:    []string{"tripsy uploads create --purpose trip_cover --filename cover.jpg --content-type image/jpeg"},
		},
		{
			Name:     "request",
			Usage:    "tripsy request METHOD PATH [--query key=value] [--data JSON] [--set key=value]",
			Summary:  "Make a raw Tripsy API request for endpoints not yet wrapped by a friendly command.",
			Examples: []string{"tripsy request GET /v1/me", "tripsy request PATCH /v1/me --data '{\"timezone\":\"Europe/Rome\"}'"},
		},
		{
			Name:     "commands",
			Usage:    "tripsy commands [--json]",
			Summary:  "Print the command catalog for humans or agents.",
			Examples: []string{"tripsy commands --json", "tripsy trips --help --agent"},
		},
		{
			Name:     "doctor",
			Usage:    "tripsy doctor [--verbose]",
			Summary:  "Check config, token presence, and authenticated API access.",
			Examples: []string{"tripsy doctor", "tripsy doctor --verbose --json"},
		},
		{
			Name:     "version",
			Usage:    "tripsy version",
			Summary:  "Print the Tripsy CLI version.",
			Examples: []string{"tripsy --version", "tripsy version --json"},
		},
	}
}

func resourceCommandSpec(plural, singular, summary, createExample string) commandSpec {
	updateArgs := "--notes 'Updated notes'"
	if plural == "expenses" {
		updateArgs = "--price 82"
	}
	gotchas := []string{
		fmt.Sprintf("Use --trip for every %s command because the public API scopes %s under a trip.", singular, plural),
		"Use list --details to print each item in show format in the terminal, with one request per page.",
	}
	if plural == "transportations" {
		gotchas = append(gotchas, api.TransportationTypeGuidance)
	}
	return commandSpec{
		Name:        plural,
		Usage:       fmt.Sprintf("tripsy %s <list|show|create|update|delete> --trip <trip-id>", plural),
		Summary:     summary + ".",
		Subcommands: []string{"list", "show", "create", "update", "delete"},
		Examples: []string{
			fmt.Sprintf("tripsy %s list --trip 42", plural),
			createExample,
			fmt.Sprintf("tripsy %s update --trip 42 <id> %s", plural, updateArgs),
		},
		Gotchas: gotchas,
	}
}

func findCommand(name string) (commandSpec, bool) {
	name = cmp.Or(commandAliases[name], name)
	for _, command := range commandCatalog() {
		if command.Name == name {
			return command, true
		}
	}
	return commandSpec{}, false
}

func rootHelp() string {
	return strings.TrimSpace(`Tripsy CLI

Usage:
  tripsy [--json] [--quiet] [--api-base URL] [--token TOKEN] <command>

Commands:
  auth              Authenticate and manage tokens
  me                Show or update your Tripsy profile
  trips             Manage trips
  hostings          Manage lodging plans inside a trip
  activities        Manage trip activities
  transportations   Manage flights, trains, cars, and other transport
  expenses          Manage trip expenses
  categories        Manage custom activity categories
  collaborators     Manage trip guests and travel status
  guests            List favorite guests and pending invitations
  emails            Manage alternative email addresses
  inbox             Review unprocessed automation emails
  documents         Attach, move, upload, and read documents
  uploads           Create raw signed upload URLs
  request           Make a raw API request
  commands          Print the command catalog
  doctor            Diagnose local CLI state
  version           Print the CLI version

Output:
  Human output is used in terminals. JSON envelopes are used with --json or when piped.
  Use --quiet for raw JSON data without the envelope.

Configuration:
  Tokens are stored in macOS Keychain when available, with file fallback elsewhere.
  Non-secret config is stored in ~/.config/tripsy-cli/credentials.json.
  TRIPSY_TOKEN and TRIPSY_API_BASE override stored values.
  TRIPSY_AUTH_BACKEND controls token storage: auto, keychain, or file.
`) + "\n"
}

func commandsHuman() string {
	var b strings.Builder
	b.WriteString("Commands\n")
	for _, command := range commandCatalog() {
		b.WriteString("  ")
		b.WriteString(command.Name)
		b.WriteString(" - ")
		b.WriteString(command.Summary)
		b.WriteString("\n")
	}
	return b.String()
}

func commandHelp(command commandSpec) string {
	var b strings.Builder
	b.WriteString(command.Name)
	b.WriteString("\n\nUsage:\n  ")
	b.WriteString(command.Usage)
	b.WriteString("\n\n")
	b.WriteString(command.Summary)
	b.WriteString("\n")
	if len(command.Subcommands) > 0 {
		b.WriteString("\nSubcommands:\n")
		for _, subcommand := range command.Subcommands {
			b.WriteString("  ")
			b.WriteString(subcommand)
			b.WriteString("\n")
		}
	}
	if len(command.Examples) > 0 {
		b.WriteString("\nExamples:\n")
		for _, example := range command.Examples {
			b.WriteString("  ")
			b.WriteString(example)
			b.WriteString("\n")
		}
	}
	if len(command.Gotchas) > 0 {
		b.WriteString("\nGotchas:\n")
		for _, gotcha := range command.Gotchas {
			b.WriteString("  ")
			b.WriteString(gotcha)
			b.WriteString("\n")
		}
	}
	return b.String()
}
