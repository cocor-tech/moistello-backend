package adminmatrix

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// endpoint is one privileged route, as documented or as registered.
type endpoint struct {
	method  string
	path    string
	auth    string // required JWT role, or "admin-api-key"
	handler string
}

func (e endpoint) key() string { return e.method + " " + e.path }

func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", "..", ".."}, parts...)...)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(raw)
}

// documentedEndpoints parses the operator matrix. The doc is the artefact
// operators audit from, so it is the source under verification rather than
// duplicating the list in Go.
func documentedEndpoints(t *testing.T) []endpoint {
	t.Helper()
	var rows []endpoint
	for _, line := range strings.Split(repoFile(t, "docs", "security", "admin-endpoint-role-matrix.md"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 6 {
			continue
		}
		method := strings.TrimSpace(cells[1])
		switch method {
		case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			continue // header / separator rows
		}
		rows = append(rows, endpoint{
			method:  method,
			path:    strings.TrimSpace(cells[2]),
			auth:    strings.TrimSpace(cells[3]),
			handler: strings.TrimSpace(cells[4]),
		})
	}
	if len(rows) == 0 {
		t.Fatal("no endpoint rows parsed from the role matrix — table format changed?")
	}
	return rows
}

var (
	adminRouteRe  = regexp.MustCompile(`(?m)^\s*admin\.(GET|POST|PUT|PATCH|DELETE)\("([^"]+)",\s*([A-Za-z]+)\.([A-Za-z]+)\)`)
	handlerTypeRe = regexp.MustCompile(`([A-Za-z]+) \*handler\.([A-Za-z]+)`)
	metricsRe     = regexp.MustCompile(`(?m)^\s*r\.GET\("/metrics",\s*middleware\.AdminAPIKeyMiddleware\(.*promhttp\.Handler\(\)`)
	roleCheckRe   = regexp.MustCompile(`role != "([^"]+)"`)
)

// registeredEndpoints extracts the privileged routes from router.go: every
// route on the admin group (gated by AdminMiddleware, whose admitted role is
// read from middleware/auth.go) plus the API-key-protected /metrics route.
func registeredEndpoints(t *testing.T) []endpoint {
	t.Helper()
	router := repoFile(t, "internal", "api", "router.go")
	auth := repoFile(t, "internal", "api", "middleware", "auth.go")

	// The admin group must exist and be gated by AdminMiddleware; without
	// that, the matrix's role column would be fiction.
	groupAt := strings.Index(router, `admin := authenticated.Group("/admin")`)
	if groupAt < 0 {
		t.Fatal(`router.go no longer registers admin := authenticated.Group("/admin")`)
	}
	if !strings.Contains(router[groupAt:], "admin.Use(middleware.AdminMiddleware())") {
		t.Fatal("admin group is not gated by middleware.AdminMiddleware()")
	}

	// The single role AdminMiddleware admits, from its own comparison.
	fnAt := strings.Index(auth, "func AdminMiddleware()")
	if fnAt < 0 {
		t.Fatal("middleware/auth.go no longer defines AdminMiddleware")
	}
	m := roleCheckRe.FindStringSubmatch(auth[fnAt:])
	if m == nil {
		t.Fatal(`AdminMiddleware no longer checks role != "<role>" — update this test with the new gate`)
	}
	requiredRole := m[1]

	// Receiver variable -> handler type, from NewRouter's parameters
	// (e.g. adminHandler *handler.AdminHandler).
	handlerTypes := map[string]string{}
	for _, hm := range handlerTypeRe.FindAllStringSubmatch(router, -1) {
		handlerTypes[hm[1]] = hm[2]
	}

	var routes []endpoint
	for _, rm := range adminRouteRe.FindAllStringSubmatch(router, -1) {
		typ, ok := handlerTypes[rm[3]]
		if !ok {
			t.Fatalf("admin route %s %s uses unknown handler receiver %q", rm[1], rm[2], rm[3])
		}
		routes = append(routes, endpoint{
			method:  rm[1],
			path:    "/v1/admin" + rm[2],
			auth:    requiredRole,
			handler: typ + "." + rm[4],
		})
	}
	if len(routes) == 0 {
		t.Fatal("no admin.* routes found in router.go — registration style changed?")
	}

	if !metricsRe.MatchString(router) {
		t.Fatal("GET /metrics is no longer registered behind AdminAPIKeyMiddleware with promhttp.Handler")
	}
	routes = append(routes, endpoint{
		method:  http.MethodGet,
		path:    "/metrics",
		auth:    "admin-api-key",
		handler: "promhttp.Handler",
	})
	return routes
}

// TestAdminEndpointRoleMatrix keeps the documented matrix honest (#986):
// every registered privileged endpoint is documented with the auth the code
// actually requires and the handler actually registered, and no documented
// row is stale. Changing a role in the matrix (or re-gating a route in
// code) fails here, naming the endpoint.
func TestAdminEndpointRoleMatrix(t *testing.T) {
	documented := map[string]endpoint{}
	for _, row := range documentedEndpoints(t) {
		if _, dup := documented[row.key()]; dup {
			t.Errorf("matrix lists %s twice", row.key())
		}
		documented[row.key()] = row
	}

	registered := map[string]endpoint{}
	for _, route := range registeredEndpoints(t) {
		registered[route.key()] = route
		row, ok := documented[route.key()]
		if !ok {
			t.Errorf("registered privileged route %s (auth %q, handler %s) is missing from docs/security/admin-endpoint-role-matrix.md",
				route.key(), route.auth, route.handler)
			continue
		}
		if row.auth != route.auth {
			t.Errorf("%s: matrix requires auth %q but the code requires %q — fix the matrix or the gate",
				route.key(), row.auth, route.auth)
		}
		if row.handler != route.handler {
			t.Errorf("%s: matrix names handler %q but the registered handler is %q",
				route.key(), row.handler, route.handler)
		}
	}
	for key, row := range documented {
		if _, ok := registered[key]; !ok {
			t.Errorf("matrix lists %s (auth %q) but no such privileged route is registered — remove or fix the row",
				key, row.auth)
		}
	}
}
