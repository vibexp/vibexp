//go:build integration

package isolation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/server/openapispec"
)

type object = map[string]any

// usedEntries are the entries of pathKinds, fieldKinds and notIdentifiers that
// a request needed. Requests are built one after the other.
var usedEntries = map[string]bool{}

func fieldKind(name string) (kind, bool) {
	k, ok := fieldKinds[name]
	usedEntries[name] = usedEntries[name] || ok
	return k, ok
}

// spec is the bundled OpenAPI document.
type spec struct{ doc object }

func loadSpec(t *testing.T) spec {
	t.Helper()
	var doc object
	require.NoError(t, json.Unmarshal(openapispec.JSON, &doc))
	return spec{doc: doc}
}

// resolve follows a $ref.
func (s spec) resolve(node any) object {
	o, _ := node.(object)
	for {
		ref, ok := o["$ref"].(string)
		if !ok {
			return o
		}
		var target any = s.doc
		for part := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
			target = target.(object)[part]
		}
		o = target.(object)
	}
}

// restOperation is what the document says about one operation.
type restOperation struct {
	id, method, path string
	parameters       []object
	bodyType         string
	body             object
}

func (o restOperation) name() string { return o.method + " " + o.path }

func (s spec) operations(t *testing.T) []restOperation {
	t.Helper()
	var operations []restOperation
	paths := s.doc["paths"].(object)
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		item := paths[path].(object)
		for _, method := range []string{"get", "post", "put", "patch", "delete"} {
			if node, ok := item[method].(object); ok {
				operations = append(operations, s.operation(t, path, method, item, node))
			}
		}
	}
	return operations
}

// operation reads one method of a path item.
func (s spec) operation(t *testing.T, path, method string, item, node object) restOperation {
	t.Helper()
	op := restOperation{id: node["operationId"].(string), method: strings.ToUpper(method), path: path}
	op.parameters = s.parameters(item, node)
	if content, ok := s.resolve(node["requestBody"])["content"].(object); ok {
		require.Lenf(t, content, 1, "%s takes several body types; teach the suite which to send", op.id)
		for contentType, media := range content {
			op.bodyType, op.body = contentType, s.resolve(media.(object)["schema"])
		}
	}
	return op
}

// parameters returns the parameters of the path item, then those of the operation.
func (s spec) parameters(item, node object) []object {
	var resolved []object
	for _, list := range []any{item["parameters"], node["parameters"]} {
		parameters, _ := list.([]any)
		for _, p := range parameters {
			resolved = append(resolved, s.resolve(p))
		}
	}
	return resolved
}

// builder turns a restOperation into an operation: it finds the identifiers
// and makes up a value for everything else that is required.
type builder struct {
	t    *testing.T
	spec spec
	op   restOperation
	// values are the requestValues.
	values map[string]object
	// slots are the identifiers found so far.
	slots []slot
	// bare leaves out optional identifiers; filter is the one optional query
	// parameter to send. They are for the calls about A alone.
	bare   bool
	filter string
}

// hole stands for the identifier of slot number hole in a request template.
type hole int

func (b *builder) hole(name string, k kind) hole {
	b.slots = append(b.slots, slot{name: name, kind: k})
	return hole(len(b.slots) - 1)
}

// buildREST returns the operation, once for each of its typeVariants. For one
// that reads it also returns the further ways to ask for A alone: without the
// optional identifiers, in a team without settings of its own, and with each
// filter.
func buildREST(t *testing.T, w *world, s spec, op restOperation) (reaching, own []operation) {
	t.Helper()
	values := requestValues(w.externalURL)
	build := func(name string, b *builder) operation {
		b.t, b.spec, b.op, b.values = t, s, op, values
		return b.build(w, name)
	}
	main := build("", &builder{})
	reaching = []operation{main}
	general := values[op.id]
	for _, variant := range typeVariants[op.id] {
		combined := object{}
		maps.Copy(combined, general)
		maps.Copy(combined, variant)
		values[op.id] = combined
		reaching = append(reaching, build(" with "+variantName(variant), &builder{}))
	}
	if general == nil {
		delete(values, op.id)
	} else {
		values[op.id] = general
	}
	if !main.readOnly {
		return reaching, nil
	}
	bare := build(" without optional identifiers", &builder{bare: true})
	if len(bare.slots) < len(main.slots) {
		own = append(own, bare)
	}
	if len(bare.slots) == 1 && bare.scoped && bare.slots[0].kind == teamID {
		inherits := build(" in a team without settings", &builder{bare: true})
		inherits.slots = []slot{{name: bare.slots[0].name, kind: emptyTeamID}}
		inherits.mayFail = true
		own = append(own, inherits)
	}
	for _, p := range op.parameters {
		if name, ok := s.filter(p); ok {
			own = append(own, build(" with "+name, &builder{bare: true, filter: name}))
		}
	}
	return reaching, own
}

// variantName describes a typeVariants entry: the values it sets, and a custom
// identifier when that is all it changes.
func variantName(variant object) string {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(variant)) {
		_, identifier := variant[name].(kind)
		switch {
		case identifier && len(variant) == 1:
			names = append(names, "custom "+name)
		case !identifier:
			names = append(names, fmt.Sprintf("%s %v", name, variant[name]))
		}
	}
	return strings.Join(names, ", ")
}

// filter returns the name of a parameter that is an optional query filter: not
// required, not an identifier and not listed in notFilters.
func (s spec) filter(p object) (string, bool) {
	name := p["name"].(string)
	required, _ := p["required"].(bool)
	if p["in"] != "query" || required || notFilters[name] != "" || (&builder{spec: s}).isIdentifier(name, s.resolve(p["schema"])) {
		return "", false
	}
	return name, true
}

func (b *builder) build(w *world, name string) operation {
	op := b.op
	path := b.pathTemplate()
	query := b.queryTemplate()
	var body any
	if op.body != nil {
		body = b.sample("", op.body)
	}
	return operation{
		id: op.id, name: op.name() + name, slots: b.slots, scoped: b.scoped(path), readOnly: op.method == http.MethodGet || readsWithPost[op.id],
		send: func(t *testing.T, cred credential, ids []string) response {
			t.Helper()
			req := request{method: op.method, target: fillPath(op.path, path, ids)}
			if len(query) > 0 {
				req.target += "?" + fillQuery(query, ids)
			}
			if body != nil {
				req.body, req.contentType = encodeBody(t, op.bodyType, fill(body, ids))
			}
			return w.do(t, cred, req)
		},
	}
}

// scoped reports whether the first path parameter is the team or organization
// the operation belongs to.
func (b *builder) scoped(path []any) bool {
	return path[0] == hole(0) && (strings.Contains(b.op.path, "/{team_id}") ||
		strings.HasPrefix(b.op.path, "/api/v1/teams/{id}") || b.slots[0].kind == organizationID)
}

// fillQuery encodes the query template with the holes replaced by identifiers.
// A list becomes one value per element.
func fillQuery(query object, ids []string) string {
	values := url.Values{}
	for name, v := range query {
		filled := fill(v, ids)
		list, ok := filled.([]any)
		if !ok {
			list = []any{filled}
		}
		for _, value := range list {
			values.Add(name, fmt.Sprint(value))
		}
	}
	return values.Encode()
}

// pathTemplate returns the value of each path parameter in order.
func (b *builder) pathTemplate() []any {
	var values []any
	segments := strings.Split(b.op.path, "/")
	for i, segment := range segments {
		if !strings.HasPrefix(segment, "{") {
			continue
		}
		upTo := strings.Join(segments[:i+1], "/")
		if value, ok := pathConstants[segment]; ok {
			values = append(values, value)
			continue
		}
		k, ok := fieldKind(b.op.id + "." + strings.Trim(segment, "{}"))
		if !ok {
			k = pathKind(b.op.path, upTo)
		}
		require.NotEmptyf(b.t, k, "%s: say in pathKinds what %s refers to, and seed it", b.op.name(), segment)
		values = append(values, b.hole(segment, k))
	}
	return append(values, nil) // never empty, so callers can look at the first
}

func (b *builder) queryTemplate() object {
	values := object{}
	for _, p := range b.op.parameters {
		name, in := p["name"].(string), p["in"].(string)
		if in == "path" {
			continue
		}
		schema := b.spec.resolve(p["schema"])
		required, _ := p["required"].(bool)
		require.Falsef(b.t, in != "query" && required, "%s: the suite does not send %s parameters", b.op.name(), in)
		if in == "header" || in == "cookie" {
			require.NotEmptyf(b.t, notFilters[name], "%s: the suite does not send the %s %q", b.op.name(), in, name)
		}
		if in == "query" && (required || name == b.filter || (!b.bare && b.isIdentifier(name, schema))) {
			values[name] = b.sample(name, schema)
		}
	}
	return values
}

// isIdentifier reports whether a query parameter or property names a record.
func (b *builder) isIdentifier(name string, schema object) bool {
	last := name[strings.LastIndexByte(name, '.')+1:]
	if notIdentifiers[last] != "" {
		usedEntries[last] = true
		return false
	}
	items := b.spec.resolve(schema["items"])
	return schema["format"] == "uuid" || items["format"] == "uuid" ||
		strings.HasSuffix(last, "_id") || strings.HasSuffix(last, "_ids") ||
		strings.HasSuffix(last, "_slug") || strings.HasSuffix(last, "_slugs")
}

// sample makes up a value for the property name of a request. It leaves out
// optional properties unless they are identifiers or the operation needs them.
func (b *builder) sample(name string, schema object) any {
	schema = b.spec.resolve(schema)
	if value, ok := b.override(name); ok {
		return value
	}
	if value, ok := b.filterValue(name, schema); ok {
		return value
	}
	if value, ok := defaultValues[name]; ok && schema["enum"] == nil {
		return value
	}
	if b.isIdentifier(name, schema) {
		return b.identifier(name, schema)
	}
	if enum, ok := schema["enum"].([]any); ok {
		return enum[0]
	}
	for _, combined := range []string{"allOf", "oneOf", "anyOf"} {
		if parts, ok := schema[combined].([]any); ok {
			return b.sample(name, b.spec.resolve(parts[0]))
		}
	}
	return b.sampleOfType(name, schema)
}

// filterValue returns the filterValues entry for the filter being sent, encoded
// as JSON when the parameter is a string but the value is structured.
func (b *builder) filterValue(name string, schema object) (any, bool) {
	value, ok := filterValues[name]
	if !ok || name != b.filter || schema["enum"] != nil {
		return nil, false
	}
	if _, structured := value.(object); !structured || schema["type"] != "string" {
		return value, true
	}
	encoded, err := json.Marshal(value)
	require.NoError(b.t, err)
	return string(encoded), true
}

// identifier returns the hole for a property that names a record, in a list
// when the schema is an array.
func (b *builder) identifier(name string, schema object) any {
	last := name[strings.LastIndexByte(name, '.')+1:]
	k, ok := fieldKind(b.op.id + "." + last)
	if !ok {
		k, ok = fieldKind(last)
	}
	require.Truef(b.t, ok, "%s: say in fieldKinds what %q refers to, or in notIdentifiers that it names no record",
		b.op.name(), name)
	if schema["type"] == "array" {
		return []any{b.hole(name, k)}
	}
	return b.hole(name, k)
}

func (b *builder) sampleOfType(name string, schema object) any {
	schemaType := schema["type"]
	if types, ok := schemaType.([]any); ok {
		schemaType = types[0]
		if schemaType == "null" {
			schemaType = types[len(types)-1]
		}
	}
	switch schemaType {
	case "object":
		return b.sampleObject(name, schema)
	case "array":
		return []any{b.sample(name+"[]", b.spec.resolve(schema["items"]))}
	case "boolean":
		return true
	case "integer", "number":
		if minimum, ok := schema["minimum"]; ok && minimum != 0.0 {
			return minimum
		}
		return 1
	case "string":
		switch schema["format"] {
		case "email":
			return "isolation@example.com"
		case "uri":
			return "https://example.com/isolation"
		case "date-time":
			return "2100-01-01T00:00:00Z"
		case "date":
			return "2100-01-01"
		}
		return "isolation"
	}
	require.Failf(b.t, "unknown schema", "%s: the suite cannot make up a value for %q: %v", b.op.name(), name, schema)
	return nil
}

func (b *builder) sampleObject(name string, schema object) any {
	value := object{}
	properties, _ := schema["properties"].(object)
	required, _ := schema["required"].([]any)
	for _, property := range slices.Sorted(maps.Keys(properties)) {
		full := strings.TrimPrefix(name+"."+property, ".")
		propertySchema := b.spec.resolve(properties[property])
		_, overridden := b.values[b.op.id][full]
		if overridden || slices.Contains(required, any(property)) || (!b.bare && b.isIdentifier(full, propertySchema)) {
			value[property] = b.sample(full, propertySchema)
			continue
		}
		require.Falsef(b.t, !b.bare && b.namesRecord(full, propertySchema, 0),
			"%s: the optional %q can name a record; say in requestValues what to send", b.op.name(), full)
	}
	return value
}

// namesRecord reports whether an object or list has an identifier somewhere in it.
func (b *builder) namesRecord(name string, schema object, depth int) bool {
	const deepest = 5 // a schema can contain itself
	if depth > deepest {
		return false
	}
	if items := b.spec.resolve(schema["items"]); items != nil && b.namesRecord(name+"[]", items, depth+1) {
		return true
	}
	for _, combined := range []string{"allOf", "oneOf", "anyOf"} {
		parts, _ := schema[combined].([]any)
		for _, part := range parts {
			if b.namesRecord(name, b.spec.resolve(part), depth+1) {
				return true
			}
		}
	}
	properties, _ := schema["properties"].(object)
	for property, node := range properties {
		propertySchema := b.spec.resolve(node)
		if b.isIdentifier(name+"."+property, propertySchema) || property == "ids" ||
			b.namesRecord(name+"."+property, propertySchema, depth+1) {
			return true
		}
	}
	return false
}

// override returns the value the operation's entry in requestValues has for a
// property. A kind in it becomes an identifier.
func (b *builder) override(name string) (any, bool) {
	value, ok := b.values[b.op.id][name]
	if !ok || name == "" {
		return nil, false
	}
	return b.holes(name, value), true
}

func (b *builder) holes(name string, value any) any {
	switch v := value.(type) {
	case kind:
		return b.hole(name, v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = b.holes(name, v[i])
		}
		return out
	case object:
		out := object{}
		for _, key := range slices.Sorted(maps.Keys(v)) {
			out[key] = b.holes(name+"."+key, v[key])
		}
		return out
	}
	return value
}

// fill replaces the holes of a template by identifiers.
func fill(template any, ids []string) any {
	switch v := template.(type) {
	case hole:
		if n := json.Number(ids[v]); len(ids[v]) == 6 {
			if _, err := n.Int64(); err == nil {
				return n
			}
		}
		return ids[v]
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = fill(v[i], ids)
		}
		return out
	case object:
		out := object{}
		for key := range v {
			out[key] = fill(v[key], ids)
		}
		return out
	}
	return template
}

func fillPath(path string, values []any, ids []string) string {
	segments := strings.Split(path, "/")
	n := 0
	for i, segment := range segments {
		if strings.HasPrefix(segment, "{") {
			segments[i] = url.PathEscape(fmt.Sprint(fill(values[n], ids)))
			n++
		}
	}
	return strings.Join(segments, "/")
}

func encodeBody(t *testing.T, contentType string, body any) (encoded []byte, header string) {
	t.Helper()
	if contentType != "multipart/form-data" {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		return encoded, contentType
	}
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for name, value := range body.(object) {
		if name == "file" {
			part, err := form.CreateFormFile(name, "isolation.txt")
			require.NoError(t, err)
			_, err = part.Write([]byte("isolation"))
			require.NoError(t, err)
			continue
		}
		require.NoError(t, form.WriteField(name, fmt.Sprint(value)))
	}
	require.NoError(t, form.Close())
	return buf.Bytes(), form.FormDataContentType()
}

// pathKind returns what the path parameter at the end of upTo refers to: the
// entry of pathKinds with the longest match.
func pathKind(path, upTo string) kind {
	longest := ""
	for entry := range pathKinds {
		suffix, rest, _ := strings.Cut(entry, " ")
		if strings.HasSuffix(upTo, suffix) && strings.HasPrefix(path[len(upTo):], rest) && len(entry) > len(longest) {
			longest = entry
		}
	}
	usedEntries[longest] = true
	return pathKinds[longest]
}
