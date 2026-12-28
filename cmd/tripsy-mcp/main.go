package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/tripsyapp/cli/v2/internal/cli"
	"github.com/tripsyapp/cli/v2/internal/mcpserver"
)

const (
	openAIAppsChallengeResponse = "aYBlXTk9xrrpyW7v1pieVqn9w9BxXjRLWPak0uJtkqc"
	mcpDocumentationURL         = "https://tripsy.help/article/97-ai-tools"
)

func main() {
	var opts mcpserver.Options
	var transport string
	var httpAddr string
	var httpPath string
	var httpStateless bool
	var httpJSON bool
	var httpRequireBearer bool
	var publicURL string
	var oauthIssuer string
	var oauthUserinfoEndpoint string
	var oauthScopes string
	var showVersion bool

	flags := flag.NewFlagSet("tripsy-mcp", flag.ExitOnError)
	flags.StringVar(&opts.APIBase, "api-base", "", "Tripsy API base URL; defaults to TRIPSY_API_BASE, stored config, or https://api.tripsy.app")
	flags.StringVar(&opts.Token, "token", "", "Tripsy API token for stdio mode; HTTP tool calls require client bearer tokens")
	flags.StringVar(&opts.ConfigDir, "config-dir", "", "Tripsy CLI config directory; defaults to TRIPSY_CONFIG_DIR or ~/.config/tripsy-cli")
	flags.BoolVar(&opts.DisableRawRequest, "disable-raw-request", false, "do not expose the broad tripsy_raw_request MCP tool")
	flags.StringVar(&transport, "transport", "stdio", "MCP transport: stdio or http")
	flags.StringVar(&httpAddr, "http-addr", "127.0.0.1:8787", "listen address for --transport=http")
	flags.StringVar(&httpPath, "http-path", "/mcp", "HTTP endpoint path for --transport=http")
	flags.BoolVar(&httpStateless, "http-stateless", false, "run streamable HTTP without MCP session retention")
	flags.BoolVar(&httpJSON, "http-json-response", false, "prefer application/json responses for streamable HTTP")
	flags.BoolVar(&httpRequireBearer, "http-require-bearer", false, "deprecated; HTTP tool calls always require Authorization: Bearer from the client")
	flags.StringVar(&publicURL, "public-url", os.Getenv("TRIPSY_MCP_PUBLIC_URL"), "public HTTPS base URL for OAuth discovery, such as https://mcp.tripsy.app")
	flags.StringVar(&oauthIssuer, "oauth-issuer", os.Getenv("TRIPSY_OAUTH_ISSUER"), "OAuth issuer for hosted MCP discovery, such as https://my.tripsy.app")
	flags.StringVar(&oauthUserinfoEndpoint, "oauth-userinfo-endpoint", os.Getenv("TRIPSY_OAUTH_USERINFO_ENDPOINT"), "OAuth userinfo endpoint for validating bearer access tokens; defaults to <oauth-issuer>/oauth/userinfo")
	flags.StringVar(&oauthScopes, "oauth-scopes", firstNonEmpty(os.Getenv("TRIPSY_OAUTH_SCOPES"), "profile email"), "space-separated OAuth scopes advertised by the hosted MCP server")
	flags.BoolVar(&showVersion, "version", false, "print version and exit")
	flags.BoolVar(&showVersion, "v", false, "print version and exit")
	_ = flags.Parse(os.Args[1:])

	opts.Version = cli.Version
	httpTransport := isHTTPTransport(transport)
	if httpTransport {
		httpRequireBearer = true
		opts.RequestTokenOnly = true
	}
	if showVersion {
		fmt.Println(versionString())
		return
	}

	server, info, err := mcpserver.New(opts)
	if err != nil {
		log.Fatal(err)
	}

	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "", "stdio":
		if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
			log.Fatal(err)
		}
	case "http", "streamable-http":
		runHTTP(server, info, httpAddr, httpPath, httpStateless, httpJSON, httpRequireBearer, hostedOAuthConfig{
			publicURL:            publicURL,
			issuer:               oauthIssuer,
			userinfoEndpoint:     oauthUserinfoEndpoint,
			scopes:               strings.Fields(oauthScopes),
			resourceMetadataPath: "/.well-known/oauth-protected-resource",
		})
	default:
		log.Fatalf("unsupported transport %q; expected stdio or http", transport)
	}
}

func isHTTPTransport(transport string) bool {
	switch strings.ToLower(strings.TrimSpace(transport)) {
	case "http", "streamable-http":
		return true
	default:
		return false
	}
}

type hostedOAuthConfig struct {
	publicURL            string
	issuer               string
	userinfoEndpoint     string
	scopes               []string
	resourceMetadataPath string
}

func runHTTP(server *mcp.Server, info mcpserver.RuntimeInfo, addr, path string, stateless, jsonResponse, requireBearer bool, oauthConfig hostedOAuthConfig) {
	httpHandler := newMCPHTTPHandler(server, stateless, jsonResponse, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if requireBearer {
		verifier := mcpserver.BearerTokenVerifier(info.APIBase)
		authOptions := &auth.RequireBearerTokenOptions{}
		if oauthConfig.enabled() {
			verifier = mcpserver.HostedTokenVerifier(info.APIBase, oauthConfig.userinfoURL())
			authOptions.ResourceMetadataURL = oauthConfig.resourceMetadataURL()
		}
		httpHandler = requireMCPBearerToken(httpHandler, verifier, authOptions)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz)
	mux.HandleFunc("GET /.well-known/openai-apps-challenge", openAIAppsChallenge)
	if oauthConfig.enabled() {
		mux.Handle(oauthConfig.resourceMetadataPath, auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
			Resource:               joinURLPath(oauthConfig.publicURL, "/"),
			AuthorizationServers:   []string{strings.TrimRight(oauthConfig.issuer, "/")},
			ScopesSupported:        oauthConfig.scopes,
			BearerMethodsSupported: []string{"header"},
			ResourceName:           "Tripsy MCP",
			ResourceDocumentation:  "https://tripsy.app",
			ResourcePolicyURI:      "https://tripsy.app/privacy",
			ResourceTOSURI:         "https://tripsy.app/terms",
		}))
	}
	paths, err := registerMCPHTTPHandlers(mux, path, httpHandler)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Tripsy MCP listening on http://%s%s (aliases=%s api_base=%s auth_backend=%s has_token=%t require_bearer=%t)", addr, paths[0], strings.Join(paths, ","), info.APIBase, info.AuthBackend, info.HasToken, requireBearer)
	log.Fatal(newHTTPServer(addr, redirectBrowserToMCPDocumentation(mux)).ListenAndServe())
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}

func requireMCPBearerToken(next http.Handler, verifier auth.TokenVerifier, opts *auth.RequireBearerTokenOptions) http.Handler {
	// Verification can finish successfully just as the caller disconnects.
	// Skip the SDK's body reads in that case. Leave live waiters on the
	// same verification and operations already in progress alone.
	authorized := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Err() != nil {
			w.WriteHeader(http.StatusRequestTimeout)
			return
		}
		next.ServeHTTP(w, r)
	})

	// The SDK writes verifier errors verbatim into HTTP responses. Preserve
	// its challenge and status handling without forwarding provider details.
	protected := auth.RequireBearerToken(func(ctx context.Context, token string, req *http.Request) (*auth.TokenInfo, error) {
		info, err := verifier(ctx, token, req)
		switch {
		case err == nil:
			return info, nil
		case errors.Is(err, auth.ErrInvalidToken):
			return nil, auth.ErrInvalidToken
		case errors.Is(err, auth.ErrOAuth):
			return nil, auth.ErrOAuth
		default:
			return nil, errors.New("token verification failed")
		}
	}, opts)(authorized)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.Header.Get("Authorization") == "" {
			// Clients may probe for an SSE stream after anonymous initialization.
			// Decline it without triggering OAuth or exposing session events.
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "anonymous clients must use POST", http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("Authorization") == "" {
			// Only inspect small anonymous discovery messages. Authenticated tool
			// calls, including document uploads, go straight to the verifier.
			const maxDiscoveryBody = 64 << 10
			body, err := io.ReadAll(io.LimitReader(r.Body, maxDiscoveryBody+1))
			if err == nil && len(body) <= maxDiscoveryBody {
				// Use the transport's decoder so differences in JSON field casing
				// cannot disguise a protected call as a discovery request. Batches
				// and all methods outside this allowlist still require sign-in.
				message, err := jsonrpc.DecodeMessage(body)
				if request, ok := message.(*jsonrpc.Request); err == nil && ok {
					switch request.Method {
					case "initialize", "notifications/initialized", "ping", "server/discover", "tools/list":
						r = r.Clone(r.Context())
						r.Body = struct {
							io.Reader
							io.Closer
						}{bytes.NewReader(body), r.Body}
						next.ServeHTTP(w, r)
						return
					}
				}
			}
		}
		protected.ServeHTTP(w, r)
	})
}

func newMCPHTTPHandler(server *mcp.Server, stateless, jsonResponse bool, logger *slog.Logger) http.Handler {
	var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{
		Stateless:      stateless,
		JSONResponse:   jsonResponse,
		Logger:         logger,
		SessionTimeout: 30 * time.Minute,
		// Leave room for an 8 MiB inline document after base64 encoding and JSON framing.
		MaxRequestBodyBytes: 16 << 20,
	})
	if stateless {
		handler = mcpserver.CancelReadsOnDisconnect(handler)
	}
	return http.NewCrossOriginProtection().Handler(limitLargePosts(handler, 4))
}

// Bound simultaneous decoding and processing of inline documents. Keep SSE,
// small messages and cancellation independent of the large request queue.
func limitLargePosts(next http.Handler, limit int) http.Handler {
	slots := make(chan struct{}, limit)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.ContentLength < 0 || r.ContentLength > 1<<20) {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-r.Context().Done():
				return
			}
			// Apply a deadline to reading the body only, after queueing.
			controller := http.NewResponseController(w)
			if err := controller.SetReadDeadline(time.Now().Add(5 * time.Minute)); err == nil {
				defer controller.SetReadDeadline(time.Time{})
			}
		}
		next.ServeHTTP(w, r)
	})
}

func redirectBrowserToMCPDocumentation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/" || r.Header.Get("Authorization") != "" || !acceptsHTML(r.Header.Get("Accept")) {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "Accept")
		w.Header().Add("Vary", "Authorization")
		http.Redirect(w, r, mcpDocumentationURL, http.StatusFound)
	})
}

func acceptsHTML(accept string) bool {
	for _, value := range strings.Split(accept, ",") {
		mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(value))
		if err != nil || (mediaType != "text/html" && mediaType != "application/xhtml+xml") {
			continue
		}
		if quality, ok := params["q"]; ok {
			parsedQuality, err := strconv.ParseFloat(quality, 64)
			if err != nil || !(parsedQuality > 0 && parsedQuality <= 1) {
				continue
			}
		}
		return true
	}
	return false
}

func normalizeHTTPPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

func registerMCPHTTPHandlers(mux *http.ServeMux, endpoint string, handler http.Handler) ([]string, error) {
	endpoint = normalizeHTTPPath(endpoint)
	u, err := url.ParseRequestURI(endpoint)
	if err != nil || strings.ContainsAny(endpoint, " \t?#{}\\") {
		return nil, fmt.Errorf("invalid --http-path %q: expected a literal URL path", endpoint)
	}
	if strings.Contains(u.Path, "//") || (u.Path != "/" && path.Clean(u.Path) != strings.TrimSuffix(u.Path, "/")) {
		return nil, fmt.Errorf("invalid --http-path %q: use a clean path without empty or dot segments", endpoint)
	}
	if _, pattern := mux.Handler(&http.Request{Method: http.MethodGet, URL: u}); pattern != "" {
		return nil, fmt.Errorf("invalid --http-path %q: conflicts with %q", endpoint, pattern)
	}
	registered := make([]string, 0, 2)
	register := func(endpoint string) {
		pattern := endpoint
		if endpoint == "/" {
			pattern = "/{$}"
		}
		mux.Handle(pattern, handler)
		registered = append(registered, endpoint)
	}

	register(endpoint)
	if endpoint != "/" {
		register("/")
	}
	return registered, nil
}

func (c hostedOAuthConfig) enabled() bool {
	return strings.TrimSpace(c.publicURL) != "" && strings.TrimSpace(c.issuer) != ""
}

func (c hostedOAuthConfig) resourceMetadataURL() string {
	return joinURLPath(c.publicURL, c.resourceMetadataPath)
}

func (c hostedOAuthConfig) userinfoURL() string {
	if strings.TrimSpace(c.userinfoEndpoint) != "" {
		return strings.TrimSpace(c.userinfoEndpoint)
	}
	return joinURLPath(c.issuer, "/oauth/userinfo")
}

func joinURLPath(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u, err := url.Parse(base)
	if err != nil {
		return base + path
	}
	u.Path = strings.TrimRight(u.Path, "/") + path
	return u.String()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func openAIAppsChallenge(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(openAIAppsChallengeResponse + "\n"))
}

func versionString() string {
	value := "tripsy-mcp version " + cli.Version
	if cli.Commit != "" {
		value += " (" + cli.Commit + ")"
	}
	if cli.Date != "" {
		value += " " + cli.Date
	}
	return value
}
