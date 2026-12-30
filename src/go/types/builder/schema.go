package builder

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"phenix/types/version"
	v1 "phenix/types/version/v1"
)

const (
	// SchemaDialect is the JSON Schema dialect the generated bundle is written
	// against.
	SchemaDialect = "https://json-schema.org/draft/2020-12/schema"

	// PhenixDefPrefix namespaces the phenix v1 OpenAPI component schemas bundled
	// into the builder schema's $defs. Topology node and property forms resolve
	// against these definitions.
	PhenixDefPrefix = "phenix.v1."

	// openAPIRefPrefix is the reference prefix used by the phenix OpenAPI
	// documents, rewritten to local $defs references during bundling.
	openAPIRefPrefix = "#/components/schemas/"

	// localDefRef is the local reference prefix of the generated bundle.
	localDefRef = "#/$defs/"
)

// Schema returns the standalone Builder v1 JSON Schema as a freshly built map.
// It is self contained: it holds the phenix v1 component schemas under $defs and rewrites their references to "#/$defs/...".
// JSON Schema cannot express referential integrity between edges, nodes and networks. [Document.Validate] enforces it.
func Schema() map[string]any {
	defs := PhenixDefs()

	maps.Copy(defs, builderDefs())

	root := objectDef(
		[]string{
			schemaKey, revisionKey, keyMetadata, keyNodes, keyNetworks, keyEdges,
			keyViewport, keyGrid,
		},
		rootProperties(),
	)

	root[schemaKey] = SchemaDialect
	root["$id"] = SchemaURI
	root[keyTitle] = "phēnix Builder Document"
	root[keyDescription] = "One Builder diagram: its nodes, networks and connections, and how the canvas shows them. " +
		"Builder saves, downloads and uploads it."
	root["$defs"] = defs

	return root
}

// rootProperties returns the schemas of the document's own fields.
func rootProperties() map[string]any {
	return map[string]any{
		schemaKey: documented(
			constDef(SchemaURI), "Schema URI",
			"Identifies the Builder document schema. A document must name it exactly.",
			[]any{SchemaURI},
		),
		revisionKey: documented(
			constDef(SchemaRevision), "Schema Revision",
			"Revision of the Builder document schema that the document follows.",
			[]any{SchemaRevision},
		),
		keyMetadata: documented(
			ref(keyMetadata), "Metadata",
			"Identifier, name, description, provenance and notes of the document.",
			[]any{exampleMetadata()},
		),
		keyNodes: documented(
			arrayDef(ref("node")), "Nodes",
			"Items on the canvas: devices, switches, notes, groups, and the shapes, icons and lines drawn next to them.",
			[]any{[]any{
				exampleDeviceNode(), exampleSwitchNode(), exampleNoteNode(),
				exampleShapeNode(), exampleIconNode(), exampleLineNode(),
			}},
		),
		keyNetworks: documented(
			arrayDef(ref("network")), "Networks",
			"Networks (VLANs) that the switches and connections of the document belong to.",
			[]any{[]any{exampleNetwork()}},
		),
		keyEdges: documented(
			arrayDef(ref("edge")), "Connections",
			"Connections, each joining one device interface to one switch.",
			[]any{[]any{exampleEdge()}},
		),
		keyViewport: documented(
			ref(keyViewport), "Viewport",
			"Pan and zoom of the canvas when the user saved the document.",
			[]any{exampleViewport()},
		),
		keyGrid: documented(
			ref(keyGrid), "Grid",
			"Grid of the canvas. Nodes snap to it while the user's Snap to grid setting is on.",
			[]any{exampleGrid()},
		),
		keyScenarios: scenariosDef(),
		keySource: documented(
			ref(keySource), "Source",
			"Where the document came from, and the warnings from its import.",
			[]any{exampleSource()},
		),
		keyLayout: documented(
			stringDef(), "Layout",
			"ID of the automatic layout that last arranged the diagram, which the layout menu shows as current. Empty "+
				"or an unknown ID means that no layout set the positions.",
			[]any{"elk"},
		),
		keyIconSize: documentedRef(
			keyIconSize, "Icon Size",
			"Icon size of the devices, switches and groups that do not set their own. Empty means small.",
			[]any{IconSizeLarge},
		),
		keySound: documentedRef(
			keySound, "Sound Device",
			"Sound device of each KVM device that sets no sound device of its own. Publishing writes it to the topology.",
			[]any{v1.SoundHDA},
		),
		keyLayers: layersDef(),
		keyLayerSet: documentedRef(
			keyLayerSet, "Layer Set Options",
			"Options of the layer set that the layers came from, and the layer set on the server that they link "+
				"to. A publish never writes them.",
			[]any{exampleDocumentLayerSet()},
		),
		keyTemplates: templatesDef(),
		keyIcons:     iconsDef(),
	}
}

// SchemaJSON returns the Builder v1 JSON Schema as deterministic, indented
// JSON. encoding/json sorts object keys, so repeated calls are byte
// identical.
func SchemaJSON() []byte {
	return schemaJSON(Schema())
}

// schemaJSON encodes a schema as deterministic, indented JSON.
func schemaJSON(schema map[string]any) []byte {
	// A schema holds only text, numbers, bools, lists and maps, so this cannot fail.
	data, _ := json.MarshalIndent(schema, "", "  ")

	return data
}

// PhenixDefs returns the phenix v1 OpenAPI component schemas prepared for
// inclusion in a JSON Schema $defs map: keys are namespaced with
// [PhenixDefPrefix] and OpenAPI component references are rewritten to local
// $defs references.
func PhenixDefs() map[string]any {
	// The schema file is embedded, and TestPhenixDefsRewritesReferences reads it, so this cannot fail.
	doc, _ := version.ReadSchemaFile("v1")
	defs, _ := BundleOpenAPIDefs(doc, PhenixDefPrefix)

	return defs
}

// BundleOpenAPIDefs converts the component schemas of an OpenAPI document into
// a JSON Schema $defs map. Definition names are prefixed with prefix and every
// "#/components/schemas/<name>" reference is rewritten to
// "#/$defs/<prefix><name>". The conversion is deterministic and does not
// perform any I/O.
func BundleOpenAPIDefs(document []byte, prefix string) (map[string]any, error) {
	var parsed struct {
		Components struct {
			Schemas map[string]any `yaml:"schemas"`
		} `yaml:"components"`
	}

	if err := yaml.Unmarshal(document, &parsed); err != nil {
		return nil, fmt.Errorf("parsing OpenAPI document: %w", err)
	}

	defs := make(map[string]any, len(parsed.Components.Schemas))

	for _, name := range slices.Sorted(maps.Keys(parsed.Components.Schemas)) {
		schema, err := normalizeSpec(parsed.Components.Schemas[name])
		if err != nil {
			return nil, fmt.Errorf("reading OpenAPI schema %q: %w", name, err)
		}

		defs[prefix+name] = convertOpenAPISchema(schema, prefix)
	}

	return defs, nil
}

// convertOpenAPISchema rewrites OpenAPI references and converts nullable fields
// into JSON Schema 2020-12 unions.
func convertOpenAPISchema(value any, prefix string) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		nullable, _ := typed["nullable"].(bool)

		for key, val := range typed {
			if key == "nullable" {
				continue
			}

			if key == "$ref" {
				if asString, ok := val.(string); ok {
					out[key] = rewriteRef(asString, prefix)

					continue
				}
			}

			out[key] = convertOpenAPISchema(val, prefix)
		}

		if !nullable {
			return out
		}

		switch schemaType := out["type"].(type) {
		case string:
			out["type"] = []any{schemaType, "null"}

			return out
		case []any:
			if !slices.Contains(schemaType, any("null")) {
				out["type"] = append(schemaType, "null")
			}

			return out
		}

		return map[string]any{
			"anyOf": []any{
				out,
				map[string]any{"type": "null"},
			},
		}
	case []any:
		out := make([]any, len(typed))

		for i, val := range typed {
			out[i] = convertOpenAPISchema(val, prefix)
		}

		return out
	default:
		return value
	}
}

func rewriteRef(reference, prefix string) string {
	name, found := strings.CutPrefix(reference, openAPIRefPrefix)
	if !found {
		return reference
	}

	return localDefRef + prefix + name
}

func ref(name string) map[string]any {
	return map[string]any{"$ref": localDefRef + name}
}

// keys repeated across the schema document.
const (
	// schemaKey is the JSON Schema dialect keyword, which is also the name of
	// the builder document root field.
	schemaKey = "$schema"
	// revisionKey names the builder document revision field.
	revisionKey = "revision"

	keyKind        = "kind"
	keyMetadata    = "metadata"
	keyNodes       = "nodes"
	keyNetworks    = "networks"
	keyEdges       = "edges"
	keyGrid        = "grid"
	keyViewport    = "viewport"
	keyScenarios   = "scenarios"
	keySource      = "source"
	keyLayout      = "layout"
	keySpec        = "spec"
	keyAPIVersion  = "apiVersion"
	keyDigest      = "digest"
	keyType        = "type"
	keyProperties  = "properties"
	keyRequired    = "required"
	keyTitle       = "title"
	keyDescription = "description"
	keyExamples    = "examples"
	keyName        = "name"
	keyID          = "id"
	keyColor       = "color"
	keyPosition    = "position"
	keySize        = "size"
	keyNetworkID   = "networkId"
	keyCreatedBy   = "createdBy"
	keyCreatedAt   = "createdAt"
	keyUpdatedBy   = "updatedBy"
	keyUpdatedAt   = "updatedAt"
	keyNotes       = "notes"
	keyTemplates   = "templates"
	keyIcons       = "icons"

	keyIconKey         = "iconKey"
	keyIcon            = "icon"
	keyIconSize        = "iconSize"
	keySound           = "sound"
	keyLayer           = "layer"
	keyLayers          = "layers"
	keyLayerSet        = "layerSet"
	keyMatchers        = "matchers"
	keyVersion         = "version"
	keyMatchConflict   = "matchConflict"
	keyLayerOutlines   = "layerOutlines"
	keyOutlineColor    = "outlineColor"
	keyFillColor       = "fillColor"
	keyLineStyle       = "lineStyle"
	keyBorderStyle     = "borderStyle"
	keyHideDescription = "hideDescription"

	// The definitions the presentation fields refer to.
	defHexColor   = "hexColor"
	defIconRef    = "iconRef"
	defIdentifier = "identifier"
	defLayerID    = "layerId"

	// defIconNode is the definition of the payload of an icon node. The node
	// holds the payload under its kind, "icon", but that name is the
	// definition of the custom icon.
	defIconNode = "iconNode"

	keyLabel = "label"

	// digestPattern matches a digest (see [IsDigest]).
	digestPattern = `sha256:[0-9a-f]{64}`

	// base64Pattern matches standard base64 with padding and no line
	// breaks, as an icon's data is written.
	base64Pattern = `^[A-Za-z0-9+/]+={0,2}$`

	// noControlPattern matches text without control characters, as
	// [Document.Validate] requires of the document name and of the users the
	// metadata names.
	noControlPattern = `^[^\x00-\x1f\x7f]*$`

	// notePattern matches a diagram note: no control characters except newline and tab, and one character that is not white space.
	// It lists the [unicode.IsSpace] characters and does not use \s, because \s differs between Go and ECMAScript.
	notePattern = `^[^\x00-\x08\x0b-\x1f\x7f]*[^\x00-\x20\x7f\x85\p{Z}][^\x00-\x08\x0b-\x1f\x7f]*$`

	// layerLabelPattern matches the label of a layer: no control characters,
	// and at least one character that is not white space, the white space of
	// [notePattern].
	layerLabelPattern = `^[^\x00-\x1f\x7f]*[^\x00-\x20\x7f\x85\p{Z}][^\x00-\x1f\x7f]*$`

	// configNamePattern matches a name phenix gives a config: at least one
	// letter, number, underscore, at sign, period or hyphen, and nothing else
	// (see phenix/api/config.NameRegex).
	configNamePattern = `^[A-Za-z0-9_@.-]+$`

	// timePattern matches a time in [TimeLayout].
	timePattern = `^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`

	// uuidPattern matches the canonical RFC 4122 UUID text form with a known
	// version and the RFC 4122 variant, mirroring [IsUUID].
	uuidPattern = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-` +
		`[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`
)

// objectDef builds an object schema that forbids unknown properties, matching
// the strict decoding performed by [Decode].
func objectDef(required []string, properties map[string]any) map[string]any {
	def := map[string]any{
		keyType:                "object",
		"additionalProperties": false,
		keyProperties:          properties,
	}

	if len(required) > 0 {
		def[keyRequired] = anyStrings(required)
	}

	return def
}

// stringDef builds a string schema.
func stringDef() map[string]any {
	return map[string]any{keyType: "string"}
}

// nameDef builds a schema for a non-empty, whitespace-free name.
func nameDef() map[string]any {
	def := stringDef()
	def["minLength"] = 1
	def["pattern"] = `^\S+$`

	return def
}

// ipv4Octet matches one number of an IPv4 address, from 0 to 255 without
// leading zeros, as [netip.ParseAddr] reads it.
const ipv4Octet = `(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])`

// subnetDef builds the schema of the subnet of a network. The pattern cannot
// check host bits: [ParseSubnet] does.
func subnetDef() map[string]any {
	def := stringDef()
	def["pattern"] = `^(` + ipv4Octet + `\.){3}` + ipv4Octet + `/(3[0-2]|[12]?[0-9])$`

	return def
}

// ipv4Def builds the schema of an IPv4 address.
func ipv4Def() map[string]any {
	def := stringDef()
	def["format"] = "ipv4"

	return def
}

// documentNameDef builds the schema of the document name, bounded the way
// [Document.Validate] bounds it. maxLength counts characters, not bytes, so it
// is the looser of the two for names outside ASCII.
func documentNameDef() map[string]any {
	def := stringDef()
	def["maxLength"] = MaxNameBytes
	def["pattern"] = noControlPattern

	return def
}

// userDef builds the schema of a user the document metadata names, bounded
// the way [Document.Validate] bounds it. maxLength counts characters, as it
// does for the document name.
func userDef() map[string]any {
	def := stringDef()
	def["maxLength"] = MaxUserBytes
	def["pattern"] = noControlPattern

	return def
}

// timeDef builds the schema of a time of the document metadata: the one form
// of [TimeLayout]. The pattern is the rule. The format only names what the
// value is.
func timeDef() map[string]any {
	def := stringDef()
	def["format"] = "date-time"
	def["pattern"] = timePattern

	return def
}

// documented gives a schema what every Builder-owned definition and property
// of the bundle carries: a title (a short name in title case), a description
// (short plain sentences that say what it holds) and examples (values valid
// against the schema). Readers of the served schema and of the OpenAPI
// document rely on them. The Inspector sets its own field labels.
func documented(def map[string]any, title, description string, examples []any) map[string]any {
	def[keyTitle] = title
	def[keyDescription] = description
	def[keyExamples] = examples

	return def
}

// numberDef builds an unbounded number schema.
func numberDef() map[string]any {
	return map[string]any{keyType: "number"}
}

// positiveNumberDef builds a number schema restricted to strictly positive
// values, matching the strict positivity enforced by [Document.Validate].
func positiveNumberDef() map[string]any {
	return map[string]any{keyType: "number", "exclusiveMinimum": 0}
}

// boolDef builds a boolean schema.
func boolDef() map[string]any {
	return map[string]any{keyType: "boolean"}
}

// digestDef builds a schema for a "sha256:<hex>" content digest.
func digestDef() map[string]any {
	def := stringDef()
	def["pattern"] = `^` + digestPattern + `$`

	return def
}

// arrayDef builds an array schema over the given item schema.
func arrayDef(items map[string]any) map[string]any {
	return map[string]any{keyType: "array", "items": items}
}

// enumDef builds a string schema restricted to the given values.
func enumDef(values []any) map[string]any {
	def := stringDef()
	def["enum"] = values

	return def
}

// refDef wraps a reference so that every JSON Schema implementation honors
// sibling keywords such as descriptions.
func refDef(name string) map[string]any {
	return map[string]any{"allOf": []any{ref(name)}}
}

// anyStrings converts a string slice into the []any form JSON Schema keywords
// such as required and enum expect.
func anyStrings(values []string) []any {
	out := make([]any, len(values))

	for i, value := range values {
		out[i] = value
	}

	return out
}

// nodeKindKeys returns the node kinds in their canonical order.
func nodeKindKeys() []NodeKind {
	return []NodeKind{
		NodeKindDevice, NodeKindSwitch, NodeKindNote, NodeKindGroup,
		NodeKindShape, NodeKindIcon, NodeKindLine,
	}
}

// payloadDef returns the name of the definition of a node kind's payload,
// which is the name of the kind, except for an icon node.
func payloadDef(kind NodeKind) string {
	if kind == NodeKindIcon {
		return defIconNode
	}

	return string(kind)
}

// builderDefs returns the builder specific definitions of the schema bundle.
func builderDefs() map[string]any {
	defs := map[string]any{
		defIdentifier: identifierDef(),
		keyIconKey: documented(
			enumDef(iconKeyEnum()), "Icon Key",
			"Built-in icon that a node shows. Empty selects the default icon.",
			[]any{exampleIconKey},
		),
		defHexColor: hexColorDef(),
		keyLineStyle: documented(
			enumDef(styleEnum(lineStyles)), "Line Style",
			"Dash pattern of a connection line. Empty selects the automatic pattern.",
			[]any{"dashed"},
		),
		keyBorderStyle: documented(
			enumDef(styleEnum(borderStyles)), "Border Style",
			"Border pattern of a group or a shape. Empty selects the default: dashed for a group and solid for a shape.",
			[]any{"double"},
		),
		keyIconSize: documented(
			enumDef(styleEnum(iconSizes)), "Icon Size",
			"Size of a node icon: small (16 pixels), medium (24) or large (32). Empty "+
				"selects the default: the icon size of the document for a node, and small for the document.",
			[]any{IconSizeMedium},
		),
		keySound: documented(
			enumDef(styleEnum(soundDevices)), "Sound Device",
			"Sound device that QEMU emulates: hda (Intel HD Audio), ac97 (for older guests) or none. Empty means not set.",
			[]any{v1.SoundHDA},
		),
		defLayerID:        layerIDDef(),
		keyLayer:          layerDef(),
		keyLayerSet:       documentLayerSetDef(),
		defLayerSetSource: layerSetSourceDef(),
		keyMatchConflict:  matchConflictDef(),
		defIconRef:        iconRefDef(),
		keyIcon:           iconDef(),
		"template":        templateDef(),
		"templateDevice":  templateDeviceDef(),
		"templateSource":  templateSourceDef(),
		keyMetadata:       metadataDef(),
		keyPosition:       positionDef(),
		keySize:           sizeDef(),
		keyViewport:       viewportDef(),
		keyGrid:           gridDef(),
		"interfaceHandle": interfaceHandleDef(),
		"node":            nodeDef(),
		"network":         networkDef(),
		"edge":            edgeDef(),
		keySource:         sourceDef(),
	}

	defs[string(NodeKindDevice)] = deviceDef()
	defs[string(NodeKindSwitch)] = switchDef()
	defs[string(NodeKindNote)] = noteDef()
	defs[string(NodeKindGroup)] = groupDef()
	defs[payloadDef(NodeKindShape)] = shapeDef()
	defs[payloadDef(NodeKindIcon)] = iconNodeDef()
	defs[payloadDef(NodeKindLine)] = lineDef()

	return defs
}

func identifierDef() map[string]any {
	def := stringDef()
	def["format"] = "uuid"
	def["pattern"] = uuidPattern

	return documented(
		def, "Identifier",
		"Stable RFC 4122 UUID. Two identifiers that differ only by case are duplicates. Every reference repeats "+
			"the identifier exactly. The editor makes random (version 4) UUIDs.",
		[]any{exampleDeviceID},
	)
}

// documentedRef refers to a definition and documents what it is used for at
// the property that refers to it. JSON Schema 2020-12 applies the keywords
// beside a $ref, and title, description and examples are annotations.
func documentedRef(name, title, description string, examples []any) map[string]any {
	return documented(ref(name), title, description, examples)
}

// notesDef builds the schema of the diagram notes, bounded the way [Document.Validate]
// bounds them. maxLength counts characters, as it does for the document name.
func notesDef() map[string]any {
	note := stringDef()
	note["minLength"] = 1
	note["maxLength"] = MaxDiagramNoteBytes
	note["pattern"] = notePattern

	notes := arrayDef(note)
	notes["maxItems"] = MaxDiagramNotes

	return notes
}

// metadataDef builds the schema of the document metadata, bounded the way
// [Document.Validate] bounds it.
func metadataDef() map[string]any {
	notes := notesDef()

	return documented(
		objectDef([]string{keyID}, map[string]any{
			keyID: documentedRef(
				defIdentifier, "Document ID", "Identifier of the document.", []any{exampleDocumentID},
			),
			keyName: documented(
				documentNameDef(), "Name",
				fmt.Sprintf(
					"Name of the diagram, which a draft takes as its title: at most %d bytes, without control characters.",
					MaxNameBytes,
				),
				[]any{"Pump station"},
			),
			keyDescription: documented(
				stringDef(), "Description", "Free text describing the diagram.",
				[]any{"Water treatment pump station with two PLCs and an HMI."},
			),
			keyCreatedBy: documented(
				userDef(), "Created By",
				"User who first made the document. The server sets it when it creates a draft from a document that has "+
					"none, and keeps it in every later save of that draft.",
				[]any{exampleCreatedBy},
			),
			keyCreatedAt: documented(
				timeDef(), "Created At",
				"When the document was first made, as RFC 3339 in UTC with whole seconds (YYYY-MM-DDTHH:MM:SSZ). The "+
					"server sets and keeps it, as it does createdBy.",
				[]any{exampleCreatedAt},
			),
			keyUpdatedBy: documented(
				userDef(), "Updated By",
				"User whose save stored this content. On every save, the server sets it in place of any value in the request.",
				[]any{exampleUpdatedBy},
			),
			keyUpdatedAt: documented(
				timeDef(), "Updated At",
				"Time of the save that stored this content, as RFC 3339 in UTC with whole seconds. "+
					"On every save, the server sets it. It is not source.updatedAt, which is a time of the source config.",
				[]any{exampleUpdatedAt},
			),
			keyNotes: documented(
				notes, "Notes",
				fmt.Sprintf(
					"Free text notes about the diagram as a whole, at most %d. Each note is at most %d bytes in UTF-8, "+
						"is not only white space and has no control characters other than newlines and tabs. "+
						"maxLength counts characters, so outside ASCII the byte limit is the stricter limit.",
					MaxDiagramNotes, MaxDiagramNoteBytes,
				),
				[]any{exampleNotes()},
			),
		}),
		"Document Metadata",
		"Identifier, name, description, provenance and notes of a document. A publish writes no part of it to a config.",
		[]any{exampleMetadata()},
	)
}

func positionDef() map[string]any {
	return documented(
		objectDef([]string{"x", "y"}, map[string]any{
			"x": documented(numberDef(), "X", "Horizontal canvas coordinate, in pixels.", []any{exampleX}),
			"y": documented(numberDef(), "Y", "Vertical canvas coordinate, in pixels.", []any{exampleY}),
		}),
		"Position", "Point on the canvas, in canvas pixels.",
		[]any{examplePosition(exampleX, exampleY)},
	)
}

func sizeDef() map[string]any {
	return documented(
		objectDef([]string{"width", "height"}, map[string]any{
			"width": documented(
				positiveNumberDef(), "Width", "Width in canvas pixels, greater than zero.", []any{exampleWidth},
			),
			"height": documented(
				positiveNumberDef(), "Height", "Height in canvas pixels, greater than zero.", []any{exampleHeight},
			),
		}),
		"Size", "Explicit width and height of a node on the canvas.",
		[]any{exampleSize()},
	)
}

func viewportDef() map[string]any {
	return documented(
		objectDef([]string{"x", "y", "zoom"}, map[string]any{
			"x": documented(numberDef(), "Pan X", "Horizontal pan of the canvas, in screen pixels.", []any{0}),
			"y": documented(numberDef(), "Pan Y", "Vertical pan of the canvas, in screen pixels.", []any{0}),
			"zoom": documented(
				positiveNumberDef(), "Zoom", "Zoom factor of the canvas, greater than zero, where 1 is 100 percent.",
				[]any{1},
			),
		}),
		"Viewport", "Pan and zoom of the canvas.",
		[]any{exampleViewport()},
	)
}

func gridDef() map[string]any {
	return documented(
		objectDef([]string{"enabled", keySize}, map[string]any{
			"enabled": documented(boolDef(), "Grid Shown", "Whether to show the grid.", []any{true}),
			keySize: documented(
				map[string]any{keyType: "integer", "minimum": MinGridSize, "maximum": MaxGridSize},
				"Grid Size", "Spacing of the grid in canvas pixels, a whole number from 4 to 200.",
				[]any{defaultGridSize},
			),
		}),
		"Grid", "Grid of the canvas. Nodes snap to it while the user's Snap to grid setting is on.",
		[]any{exampleGrid()},
	)
}

func interfaceHandleDef() map[string]any {
	index := map[string]any{keyType: "integer", "minimum": 0}

	return documented(
		objectDef([]string{keyID, keyName, "index"}, map[string]any{
			keyID: documentedRef(
				defIdentifier, "Connection Point ID", "Identifier of the connection point, which connections name.",
				[]any{exampleHandleID},
			),
			keyName: documented(
				nameDef(), "Interface Name", "Name of the interface in the device spec, such as eth0.",
				[]any{exampleInterface},
			),
			"index": documented(
				index, "Interface Index",
				"Position of the interface in the interface list of the spec when the connection point was made. For ordering only.",
				[]any{0},
			),
		}),
		"Connection Point", "Ties a connection point on the canvas to a named interface of the device spec.",
		[]any{exampleHandle()},
	)
}

// nodeSpecDef builds the schema of a complete phenix topology node spec, as
// a device and a template hold one.
func nodeSpecDef() map[string]any {
	return documented(
		map[string]any{
			"oneOf": []any{
				ref(PhenixDefPrefix + "minimega_node"),
				ref(PhenixDefPrefix + "external_node"),
			},
		},
		"Node Spec",
		"Complete phēnix topology node spec, in the stored snake_case form. A publish writes it to the topology.",
		[]any{exampleSpec()},
	)
}

func deviceDef() map[string]any {
	return documented(
		objectDef([]string{"hostname", keySpec, "interfaces"}, map[string]any{
			"hostname": documented(
				nameDef(), "Hostname",
				"Hostname of the device, without white space. It is unique in the document, ignoring case.",
				[]any{exampleHostname},
			),
			keyIconKey: documentedRef(
				keyIconKey, "Icon", "Built-in icon of the device.", []any{exampleIconKey},
			),
			keyIcon: documentedRef(
				defIconRef, "Custom Icon", "Name of the custom icon to show in place of the built-in icon. "+
					"Empty for none.",
				[]any{exampleIconName},
			),
			keyIconSize: documentedRef(
				keyIconSize, "Icon Size", "Icon size of the device. Empty uses the icon size of the document.",
				[]any{IconSizeLarge},
			),
			keyOutlineColor: documentedRef(
				defHexColor, "Outline Color", "Border color of the device on the canvas.", []any{exampleOutlineColor},
			),
			keyFillColor: documentedRef(
				defHexColor, "Fill Color", "Background color of the device on the canvas.", []any{exampleFillColor},
			),
			keyHideDescription: documented(
				boolDef(), "Hide Description",
				"Whether to hide the description in the spec of the device on the canvas. Absent or false shows it.",
				[]any{true},
			),
			keyLayer: documentedRef(
				defLayerID, "Layer",
				"ID of the layer that the device is in. The document need not define the layer. A publish never writes it.",
				[]any{exampleLayerID},
			),
			keySpec: nodeSpecDef(),
			"interfaces": documented(
				arrayDef(ref("interfaceHandle")), "Connection Points",
				"Connection points of the device, one for each interface a connection can attach to.",
				[]any{[]any{exampleHandle()}},
			),
			"includedFrom": documented(
				nameDef(), "Included From",
				"Topology that defines the device, when the device came from an included topology. Such a device is "+
					"read-only, and a publish does not write it.",
				[]any{exampleInclude},
			),
		}),
		"Device", "Payload of a device node: a phēnix topology node and how the canvas draws it.",
		[]any{exampleDevice()},
	)
}

func switchDef() map[string]any {
	return documented(
		objectDef([]string{keyNetworkID}, map[string]any{
			keyNetworkID: documentedRef(
				defIdentifier, "Network ID", "Identifier of the network that the switch represents.",
				[]any{exampleNetworkID},
			),
			keyOutlineColor: documentedRef(
				defHexColor, "Outline Color", "Border color of the switch on the canvas.", []any{exampleOutlineColor},
			),
			keyFillColor: documentedRef(
				defHexColor, "Fill Color", "Background color of the switch on the canvas.", []any{exampleFillColor},
			),
			keyIconSize: documentedRef(
				keyIconSize, "Icon Size", "Icon size of the switch. Empty uses the icon size of the document.",
				[]any{IconSizeMedium},
			),
			keyLayer: documentedRef(
				defLayerID, "Layer",
				"ID of the layer that the network of the switch is in. The document need not "+
					"define the layer. A publish never writes it.",
				[]any{exampleLayerID + 1},
			),
		}),
		"Switch", "Payload of a switch node, which draws one network.",
		[]any{exampleSwitch()},
	)
}

func noteDef() map[string]any {
	return documented(
		objectDef([]string{"text"}, map[string]any{
			"text": documented(stringDef(), "Text", "Text of the note.", []any{exampleNoteText}),
			keyColor: documented(
				stringDef(), "Color", "Background color of the note, as CSS color text.", []any{"#ffd"},
			),
		}),
		"Note", "Payload of a note node: free text on the canvas, with no meaning in phēnix.",
		[]any{exampleNote()},
	)
}

func groupDef() map[string]any {
	return documented(
		objectDef(nil, map[string]any{
			"title": documented(
				stringDef(), "Title", "Title shown at the top of the group.", []any{exampleGroupTitle},
			),
			keyDescription: documented(
				stringDef(), "Description", "Free text shown below the title of the group.",
				[]any{"Two PLCs and the HMI that controls them."},
			),
			keyColor: documented(
				stringDef(), "Color", "Background color of the group, as CSS color text.", []any{"#eef"},
			),
			keyBorderStyle: documentedRef(
				keyBorderStyle, "Border Pattern", "Border pattern of the group.", []any{"double"},
			),
			keyIconKey: documentedRef(
				keyIconKey, "Icon", "Built-in icon next to the title of the group.", []any{"server"},
			),
			keyIcon: documentedRef(
				defIconRef, "Custom Icon", "Name of the custom icon to show in place of the built-in icon. "+
					"Empty for none.",
				[]any{exampleIconName},
			),
			keyIconSize: documentedRef(
				keyIconSize, "Icon Size", "Icon size of the group. Empty uses the icon size of the document.",
				[]any{IconSizeLarge},
			),
			"collapsed": documented(boolDef(), "Collapsed", "Whether the group is collapsed.", []any{false}),
			keyHideDescription: documented(
				boolDef(), "Hide Description",
				"Whether to hide the description of the group on the canvas. Absent or false shows it.",
				[]any{true},
			),
		}),
		"Group", "Payload of a group node: a visual container that other nodes can belong to, with no meaning in phēnix.",
		[]any{exampleGroup()},
	)
}

func shapeDef() map[string]any {
	return documented(
		objectDef([]string{"shape"}, map[string]any{
			"shape": documented(
				enumDef(anyStrings(shapeFigures)), "Figure",
				"Figure that fills the box of the node: a rectangle or a circle. In a box that is not square, the "+
					"circle is an ellipse.",
				[]any{"rectangle"},
			),
			keyLabel: documented(
				stringDef(), "Label", "Text shown at the center of the figure.", []any{exampleShapeLabel},
			),
			keyFillColor: documentedRef(
				defHexColor, "Fill Color", "Color inside the figure.", []any{exampleFillColor},
			),
			keyOutlineColor: documentedRef(
				defHexColor, "Outline Color", "Border color of the figure.", []any{exampleOutlineColor},
			),
			keyBorderStyle: documentedRef(
				keyBorderStyle, "Border Pattern", "Border pattern of the figure. Empty means solid.", []any{"dashed"},
			),
		}),
		"Shape", "Payload of a shape node: a rectangle or a circle drawn on the canvas. A publish never writes it.",
		[]any{exampleShape()},
	)
}

// iconNodeDef builds the schema of an icon node's payload, which names
// exactly one icon: a built-in key or a custom icon, each not empty.
func iconNodeDef() map[string]any {
	def := objectDef(nil, map[string]any{
		keyIconKey: documentedRef(
			keyIconKey, "Icon", "Built-in icon of the node, when it names no custom icon.",
			[]any{exampleIconNodeKey},
		),
		keyIcon: documentedRef(
			defIconRef, "Custom Icon", "Name of the custom icon of the node, when it names no built-in icon.",
			[]any{exampleIconName},
		),
		keyLabel: documented(stringDef(), "Label", "Text shown below the icon.", []any{exampleIconLabel}),
	})

	named := func(key string) map[string]any {
		return map[string]any{
			keyRequired:   []any{key},
			keyProperties: map[string]any{key: map[string]any{"minLength": 1}},
		}
	}

	def["oneOf"] = []any{named(keyIconKey), named(keyIcon)}

	return documented(
		def, "Icon Node",
		"Payload of an icon node: either a built-in icon or a custom icon, scaled to the box of "+
			"the node, with an optional label below it. A publish never writes it.",
		[]any{exampleIconMark()},
	)
}

// lineDef builds the schema of a line node's payload, bounded the way
// [Document.Validate] bounds it.
func lineDef() map[string]any {
	points := arrayDef(ref(keyPosition))
	points["minItems"] = MinLinePoints
	points["maxItems"] = MaxLinePoints

	return documented(
		objectDef([]string{"points"}, map[string]any{
			"points": documented(
				points, "Points",
				fmt.Sprintf(
					"Ends and bends of the line in order, %d to %d of them, relative to the node position. The editor "+
						"keeps the node position at the top left corner of their box.",
					MinLinePoints, MaxLinePoints,
				),
				[]any{exampleLinePoints()},
			),
			keyLabel: documented(
				stringDef(), "Label", "Text shown at the middle segment of the line.", []any{exampleLineLabel},
			),
			keyColor: documentedRef(defHexColor, "Color", "Color of the line.", []any{exampleLineColor}),
			keyLineStyle: documentedRef(
				keyLineStyle, "Line Style", "Dash pattern of the line. Empty means solid.", []any{"dashed"},
			),
			"startArrow": documented(
				boolDef(), "Start Arrow", "Whether the line has an arrowhead at its first point.", []any{false},
			),
			"endArrow": documented(
				boolDef(), "End Arrow", "Whether the line has an arrowhead at its last point.", []any{true},
			),
		}),
		"Line",
		"Payload of a line node: a polyline drawn on the canvas, tied to no node or network. "+
			"A publish never writes it.",
		[]any{exampleLine()},
	)
}

// hexColorDef builds the schema of an outline or fill color. The empty
// string is in the pattern, as it is in the iconKey enum, because the editor
// may send it for none.
func hexColorDef() map[string]any {
	def := stringDef()
	def["pattern"] = `^(` + hexColorPattern + `)?$`

	return documented(def, "Hex Color", "Opaque color as #rrggbb. Empty for none.", []any{exampleOutlineColor})
}

// styleEnum returns the enum of a line or border style, including the empty
// default.
func styleEnum(styles []string) []any {
	return append([]any{""}, anyStrings(styles)...)
}

// iconNameSchemaPattern matches an icon name's characters and length (see
// [IconNameProblem]). [Document.Validate], not the schema, checks that a
// name is neither "." nor "..".
func iconNameSchemaPattern() string {
	return fmt.Sprintf(`[A-Za-z0-9_@.-]{1,%d}`, MaxIconNameBytes)
}

// iconRefDef builds the schema of the custom icon a device, a group, an icon
// node or a template names: an icon name, which resolves to a copy in the document's
// icons or to the server's icon library's icon of that name.
func iconRefDef() map[string]any {
	def := stringDef()
	def["pattern"] = `^(` + iconNameSchemaPattern() + `)?$`

	return documented(
		def, "Custom Icon Reference",
		"Name of a custom icon: a copy in the icons of the document or, without one, the icon of that name "+
			"in the server's icon library. With neither, the node shows its built-in icon. Empty for none.",
		[]any{exampleIconName},
	)
}

// iconDef builds the schema of a custom icon. maxLength counts the base64
// text of the largest PNG an icon may be.
func iconDef() map[string]any {
	data := stringDef()
	data["maxLength"] = base64.StdEncoding.EncodedLen(MaxIconBytes)
	data["pattern"] = base64Pattern
	data["contentEncoding"] = "base64"
	data["contentMediaType"] = "image/png"

	return documented(
		objectDef(
			[]string{"data"},
			map[string]any{
				"data": documented(
					data, "Icon Data", "The PNG bytes of the icon, in standard base64 with padding and no line breaks.",
					[]any{exampleIconData},
				),
			},
		),
		"Custom Icon",
		fmt.Sprintf(
			"Custom icon: a PNG of at most %d by %d pixels and %d bytes.",
			MaxIconPixels, MaxIconPixels, MaxIconBytes,
		),
		[]any{exampleIcon()},
	)
}

// iconsDef builds the schema of the document's custom icons, bounded the way
// [ValidateIcons] bounds them. JSON Schema cannot express that the bytes
// are an accepted PNG.
func iconsDef() map[string]any {
	return documented(
		map[string]any{
			keyType:                "object",
			"maxProperties":        MaxDocumentIcons,
			"propertyNames":        map[string]any{"pattern": `^` + iconNameSchemaPattern() + `$`},
			"additionalProperties": ref(keyIcon),
		},
		"Custom Icons",
		fmt.Sprintf(
			"Copies of the custom icons that the nodes, templates and layers name, at most %d, each under its icon "+
				"name. The editor removes from a draft each copy that the icon library has with the same name "+
				"and bytes. A downloaded document has every icon that it uses. "+
				"A publish never writes them.",
			MaxDocumentIcons,
		),
		[]any{map[string]any{exampleIconName: exampleIcon()}},
	)
}

// templatesDef builds the schema of the document's templates.
func templatesDef() map[string]any {
	def := arrayDef(ref("template"))
	def["maxItems"] = MaxTemplates

	return documented(
		def, "Templates",
		fmt.Sprintf("Device templates saved with the diagram, at most %d. A publish never writes them to a config.", MaxTemplates),
		[]any{[]any{exampleTemplate()}},
	)
}

// templateDef builds the schema of a device template, bounded the way
// [Template.Issues] bounds one. maxLength counts characters, as it does for
// the document name.
func templateDef() map[string]any {
	name := stringDef()
	name["minLength"] = 1
	name["maxLength"] = MaxTemplateNameBytes
	name["pattern"] = noControlPattern

	description := stringDef()
	description["maxLength"] = MaxTemplateDescriptionBytes
	description["pattern"] = noControlPattern

	return documented(
		objectDef(
			[]string{keyID, keyName, "device"},
			map[string]any{
				keyID: documentedRef(
					defIdentifier, "Template ID", "Identifier of the template, unique among the templates of the document.",
					[]any{exampleTemplateID},
				),
				keyName: documented(
					name, "Template Name",
					fmt.Sprintf("Name under which the editor offers the template, 1 to %d bytes on one line.", MaxTemplateNameBytes),
					[]any{"Edge router"},
				),
				keyDescription: documented(
					description, "Template Description",
					fmt.Sprintf(
						"Text shown with the template, at most %d bytes on one line. A device made from the template does not get it.",
						MaxTemplateDescriptionBytes,
					),
					[]any{"VyOS router with one static interface"},
				),
				"device": documentedRef(
					"templateDevice", "Template Device", "Fields that the template sets on a device made from it.",
					[]any{exampleTemplateDevice()},
				),
				keySource: documentedRef(
					"templateSource", "Template Source",
					"Library template that this template is a copy of. Leave it out for a template made in the diagram.",
					[]any{exampleTemplateSource()},
				),
			},
		),
		"Template", "Named set of prefilled fields for a device node.",
		[]any{exampleTemplate()},
	)
}

// templateSourceDef builds the schema of the library template that a
// document's template is a copy of, bounded the way [Template.Issues] bounds
// it.
func templateSourceDef() map[string]any {
	kinds := TemplateSourceKinds()
	kindValues := make([]string, 0, len(kinds))

	for _, kind := range kinds {
		kindValues = append(kindValues, string(kind))
	}

	id := stringDef()
	id["pattern"] = templateSourceIDPattern.String()

	version := map[string]any{keyType: "integer", "minimum": 1}

	return documented(
		objectDef(
			[]string{"kind", keyID, "version"},
			map[string]any{
				"kind": documented(
					enumDef(anyStrings(kindValues)), "Source Kind",
					"Where the server keeps the library template: library (the server's template library), builtin "+
						"(a built-in template) or preloaded (a template file on the server). Only library templates change.",
					[]any{string(TemplateSourceLibrary)},
				),
				keyID: documented(
					id, "Source Template ID",
					fmt.Sprintf(
						"ID of the library template: 1 to %d letters, digits, periods, hyphens or underscores, "+
							"starting with a letter or a digit.",
						MaxTemplateSourceIDBytes,
					),
					[]any{exampleTemplateSourceID},
				),
				"version": documented(
					version, "Source Version",
					"Version of the library template when the diagram copied it. When the library has a later "+
						"version, the editor offers to update the copy. Devices made from the template do not change.",
					[]any{exampleTemplateSourceVersion},
				),
				"digest": documented(
					digestDef(), "Copy Digest",
					"Digest of the name, description and device of the copy when the diagram copied or updated it, "+
						"which shows whether the copy changed after that. Leave it out when it is not known.",
					[]any{exampleTemplateSourceDigest},
				),
			},
		),
		"Template Source",
		"Library template that a template of the diagram is a copy of, and the version that the diagram copied.",
		[]any{exampleTemplateSource()},
	)
}

// templateDeviceDef builds the schema of what a template fills in: the
// fields of a device, other than its hostname, its connection points and
// where it was included from.
func templateDeviceDef() map[string]any {
	return documented(
		objectDef(
			[]string{keySpec},
			map[string]any{
				keyIconKey: documentedRef(
					keyIconKey, "Icon", "Built-in icon of the devices made from the template.", []any{exampleIconKey},
				),
				keyIcon: documentedRef(
					defIconRef, "Custom Icon", "Name of the custom icon of the devices made from the template. Empty for none.",
					[]any{exampleIconName},
				),
				keyIconSize: documentedRef(
					keyIconSize, "Icon Size",
					"Icon size of the devices made from the template. Empty uses the icon size of the document.",
					[]any{IconSizeLarge},
				),
				keyOutlineColor: documentedRef(
					defHexColor, "Outline Color", "Border color of the devices made from the template.",
					[]any{exampleOutlineColor},
				),
				keyFillColor: documentedRef(
					defHexColor, "Fill Color", "Background color of the devices made from the template.",
					[]any{exampleFillColor},
				),
				keyHideDescription: documented(
					boolDef(), "Hide Description",
					"Whether to hide the description of the devices made from the template on the canvas.",
					[]any{true},
				),
				keyLayer: documentedRef(
					defLayerID, "Layer", "ID of the layer of the devices made from the template.",
					[]any{exampleLayerID},
				),
				keySpec: nodeSpecDef(),
			},
		),
		"Template Device",
		fmt.Sprintf("Fields that a template sets, at most %d bytes as JSON.", MaxTemplateDeviceBytes),
		[]any{exampleTemplateDevice()},
	)
}

func nodeDef() map[string]any {
	kinds := nodeKindKeys()

	enum := make([]any, len(kinds))
	discriminated := make([]any, len(kinds))

	for i, kind := range kinds {
		enum[i] = string(kind)
		discriminated[i] = kindBranch(kind, kinds)
	}

	def := objectDef(
		[]string{keyID, keyKind, keyPosition},
		map[string]any{
			keyID: documentedRef(
				defIdentifier, "Node ID", "Identifier of the node, unique among the nodes of the document.",
				[]any{exampleDeviceID},
			),
			keyKind: documented(
				enumDef(enum), "Node Kind", "Kind of the node, which is also the key of its payload.",
				[]any{string(NodeKindDevice)},
			),
			keyLabel: documented(stringDef(), "Label", "Text shown on the node.", []any{exampleHostname}),
			keyPosition: documentedRef(
				keyPosition, "Position", "Where the node is on the canvas.", []any{examplePosition(exampleX, exampleY)},
			),
			keySize: documentedRef(
				keySize, "Size", "Explicit size of the node. Without it, the editor sets the node size.",
				[]any{exampleSize()},
			),
			"parentId": documented(
				refDef(defIdentifier), "Parent Group", "Identifier of the group node that this node belongs to.",
				[]any{exampleGroupID},
			),

			string(NodeKindDevice): documentedRef(
				string(NodeKindDevice), "Device", "Payload of a device node.", []any{exampleDevice()},
			),
			string(NodeKindSwitch): documentedRef(
				string(NodeKindSwitch), "Switch", "Payload of a switch node.", []any{exampleSwitch()},
			),
			string(NodeKindNote): documentedRef(
				string(NodeKindNote), "Note", "Payload of a note node.", []any{exampleNote()},
			),
			string(NodeKindGroup): documentedRef(
				string(NodeKindGroup), "Group", "Payload of a group node.", []any{exampleGroup()},
			),
			string(NodeKindShape): documentedRef(
				payloadDef(NodeKindShape), "Shape", "Payload of a shape node.", []any{exampleShape()},
			),
			string(NodeKindIcon): documentedRef(
				payloadDef(NodeKindIcon), "Icon", "Payload of an icon node.", []any{exampleIconMark()},
			),
			string(NodeKindLine): documentedRef(
				payloadDef(NodeKindLine), "Line", "Payload of a line node.", []any{exampleLine()},
			),
		},
	)

	def["allOf"] = discriminated

	return documented(
		def, "Node", "Item on the canvas. Its payload key matches its kind.",
		[]any{exampleDeviceNode(), exampleNoteNode()},
	)
}

// kindBranch builds the if/then branch requiring a node of the given kind to
// carry its own payload and no other.
func kindBranch(kind NodeKind, kinds []NodeKind) map[string]any {
	forbidden := make([]any, 0, len(kinds)-1)

	for _, other := range kinds {
		if other == kind {
			continue
		}

		forbidden = append(forbidden, map[string]any{keyRequired: []any{string(other)}})
	}

	return map[string]any{
		"if": map[string]any{
			keyRequired:   []any{keyKind},
			keyProperties: map[string]any{keyKind: constDef(string(kind))},
		},
		"then": map[string]any{
			keyRequired: []any{string(kind)},
			"not":       map[string]any{"anyOf": forbidden},
		},
	}
}

// constDef builds a schema matching exactly one value.
func constDef(value any) map[string]any {
	return map[string]any{"const": value}
}

func networkDef() map[string]any {
	alias := map[string]any{keyType: "integer", "minimum": 1, "maximum": maxVLANAlias}

	return documented(
		objectDef(
			[]string{keyID, keyName},
			map[string]any{
				keyID: documentedRef(
					defIdentifier, "Network ID", "Identifier of the network.", []any{exampleNetworkID},
				),
				keyName: documented(
					nameDef(), "Name",
					"VLAN name, unique in the document and without white space. Device interfaces name it as their vlan.",
					[]any{exampleNetworkName},
				),
				"alias": documented(
					alias, "VLAN Alias",
					fmt.Sprintf(
						"Optional VLAN number, from 1 to %d, that a publish writes to the vlans.aliases of an experiment.",
						maxVLANAlias,
					),
					[]any{exampleAlias},
				),
				keyDescription: documented(
					stringDef(), "Description", "Free text describing the network.", []any{"Experiment network"},
				),
				keyColor: documented(
					stringDef(), "Color", "Color of the connection lines of the network, as CSS color text.",
					[]any{exampleOutlineColor},
				),
				keyLineStyle: documentedRef(
					keyLineStyle, "Line Style", "Dash pattern of the connection lines of the network.", []any{"dashed"},
				),
				"subnet": documented(
					subnetDef(), "Subnet",
					"Optional IPv4 subnet of the network, in CIDR form without host bits. The editor gives "+
						"interfaces on the network their addresses from it. A publish does not write it.",
					[]any{exampleSubnet},
				),
				"gateway": documented(
					ipv4Def(), "Gateway",
					"Optional IPv4 address of the gateway of the network, a host address of its subnet. The editor "+
						"sets it as the gateway of an interface that it gives an address. A publish does not write it.",
					[]any{exampleAddress},
				),
			},
		),
		"Network", "Network of the diagram: a VLAN in phēnix.",
		[]any{exampleNetwork()},
	)
}

func edgeDef() map[string]any {
	return documented(
		objectDef(
			[]string{keyID, "sourceNodeId", "targetNodeId", keyNetworkID},
			map[string]any{
				keyID: documentedRef(
					defIdentifier, "Connection ID", "Identifier of the connection.", []any{exampleEdgeID},
				),
				"sourceNodeId": documentedRef(
					defIdentifier, "Source Node", "Identifier of the node where the connection starts.",
					[]any{exampleDeviceID},
				),
				"sourceHandleId": documented(
					refDef(defIdentifier), "Source Connection Point", "Connection point of the source node, when it is a device.",
					[]any{exampleHandleID},
				),
				"targetNodeId": documentedRef(
					defIdentifier, "Target Node", "Identifier of the node where the connection ends.",
					[]any{exampleSwitchID},
				),
				"targetHandleId": documented(
					refDef(defIdentifier), "Target Connection Point", "Connection point of the target node, when it is a device.",
					[]any{exampleHandleID},
				),
				keyNetworkID: documentedRef(
					defIdentifier, "Network ID", "Identifier of the network of the switch that the connection joins.",
					[]any{exampleNetworkID},
				),
				keyLabel: documented(stringDef(), "Label", "Text shown on the connection.", []any{"uplink"}),
				keyColor: documented(
					stringDef(), "Color", "Line color drawn in place of the network color, as CSS color text.",
					[]any{"#c0392b"},
				),
				keyLineStyle: documented(
					refDef(keyLineStyle), "Line Style", "Dash pattern drawn in place of the network pattern.",
					[]any{"dotted"},
				),
				"route": routeDef(),
			},
		),
		"Connection",
		"Attaches a device connection point to a switch, and so to the network of the switch. The server checks "+
			"the nodes, connection points and network that the connection names, because this schema cannot.",
		[]any{exampleEdge()},
	)
}

// routeDef builds the schema of an edge route: the points an automatic layout
// drew the edge through, from the source handle to the target handle.
func routeDef() map[string]any {
	def := arrayDef(ref(keyPosition))
	def["minItems"] = minRoutePoints

	return documented(
		def, "Route",
		"Path that an automatic layout drew, in absolute canvas coordinates from the source connection point to the "+
			"target connection point. A publish never writes it.",
		[]any{exampleRoute()},
	)
}

// scenariosDef builds the schema of the Scenario configs a document names,
// bounded the way [Document.Validate] bounds them. uniqueItems compares the
// names exactly. JSON Schema cannot express that no two names differ only by
// case. maxLength counts characters, and each character of a config name is
// one byte.
func scenariosDef() map[string]any {
	name := stringDef()
	name["minLength"] = 1
	name["maxLength"] = MaxScenarioNameBytes
	name["pattern"] = configNamePattern

	def := arrayDef(name)
	def["maxItems"] = MaxScenarios
	def["uniqueItems"] = true

	return documented(
		def, "Scenarios",
		fmt.Sprintf(
			"Names of the Scenario configs to use with the diagram, at most %d. Each is a config name of at "+
				"most %d bytes, and no name occurs twice, ignoring case. A publish adds the topology to the topology "+
				"annotation of each, and an experiment that it writes can use one of them.",
			MaxScenarios, MaxScenarioNameBytes,
		),
		[]any{[]any{exampleScenarioName, exampleScenarioName + "-attack"}},
	)
}

// layerIDDef builds the schema of a layer ID, as a layer of the document
// has one and a device, a switch or a template names one.
func layerIDDef() map[string]any {
	return documented(
		map[string]any{keyType: "integer", "minimum": 0, "maximum": MaxLayerID},
		"Layer ID",
		fmt.Sprintf(
			"ID of a layer, an integer from 0 to %d. The By layer layout puts a higher ID nearer the top.", MaxLayerID,
		),
		[]any{exampleLayerID},
	)
}

// layerDef builds the schema of a layer the document defines, bounded the
// way [Document.Validate] bounds it. maxLength counts characters, as it does
// for the document name.
func layerDef() map[string]any {
	label := stringDef()
	label["minLength"] = 1
	label["maxLength"] = MaxLayerLabelBytes
	label["pattern"] = layerLabelPattern

	return documented(
		objectDef([]string{keyID, keyLabel}, map[string]any{
			keyID: documentedRef(
				defLayerID, "Layer ID", "ID of the layer, which devices and switches name.", []any{exampleLayerID},
			),
			keyLabel: documented(
				label, "Layer Label",
				fmt.Sprintf(
					"Name of the layer: at most %d bytes, not only white space and without control characters.",
					MaxLayerLabelBytes,
				),
				[]any{exampleLayerLabel},
			),
			keyIconKey: documentedRef(
				keyIconKey, "Layer Icon Key",
				"Built-in icon shown to the left of the layer label. Empty for none.",
				[]any{exampleIconKey},
			),
			keyIcon: documentedRef(
				defIconRef, "Layer Custom Icon",
				"Custom icon shown in place of the built-in icon of the layer. Empty for none.",
				[]any{exampleIconName},
			),
			keyColor: documentedRef(
				defHexColor, "Layer Color",
				"Color of the layer. The label shows in this color when the contrast is sufficient, and node outlines "+
					"when the layer outlines option is on. Empty for none.",
				[]any{exampleLayerColor},
			),
			keyMatchers: layerMatchersDef(),
		}),
		"Layer",
		"Layer of the diagram: an ID, a label and an optional icon, color and node matchers.",
		[]any{exampleLayer(exampleLayerID, exampleLayerLabel), exampleMatchedLayer()},
	)
}

// layersDef builds the schema of the layers the document defines, bounded
// the way [Document.Validate] bounds them. JSON Schema cannot express that
// no two layers have the same ID.
func layersDef() map[string]any {
	def := arrayDef(ref(keyLayer))
	def["maxItems"] = MaxLayers

	return documented(
		def, "Layers",
		fmt.Sprintf(
			"Layers of the diagram, at most %d, each with an ID that no other layer has. Devices and switches name a "+
				"layer by its ID, and the By layer layout puts a higher ID nearer the top. The list can be in any "+
				"order, and the editor writes the highest ID first. With no layers, the editor offers the placeholder "+
				"layers 0 to %d, labeled Layer 0 to Layer %d. A publish never writes them.",
			MaxLayers, PlaceholderLayers-1, PlaceholderLayers-1,
		),
		[]any{exampleLayers()},
	)
}

func sourceDef() map[string]any {
	return documented(
		objectDef(
			[]string{keyKind},
			map[string]any{
				keyKind: documented(
					enumDef([]any{
						string(SourceKindManual),
						string(SourceKindTopology),
						string(SourceKindExperiment),
					}),
					"Kind", "Source of the document: manual for a document drawn in the editor, or topology or "+
						"experiment for one made from that config.",
					[]any{string(SourceKindTopology)},
				),
				keyName: documented(stringDef(), "Name", "Name of the source config.", []any{exampleTopology}),
				keyAPIVersion: documented(
					stringDef(), "API Version", "apiVersion of the source config.", []any{exampleAPIVersion},
				),
				"topology": documented(
					stringDef(), "Topology", "Topology that an imported experiment came from, when known.",
					[]any{exampleTopology},
				),
				"importedAt": documented(
					stringDef(), "Imported At", "When the document was made from the source config, as an RFC 3339 time.",
					[]any{exampleCreatedAt},
				),
				keyDigest: documented(
					digestDef(), "Digest",
					"Digest of the identity and spec of the source config. A publish compares it with the stored config.",
					[]any{exampleDigest},
				),
				keyUpdatedAt: documented(
					stringDef(), "Source Updated At", "metadata.updated of the source config at import time.",
					[]any{exampleSourceUpdated},
				),
				"includeTopologies": documented(
					arrayDef(nameDef()), "Included Topologies",
					"includeTopologies of the source topology. A publish writes them back in place of their nodes.",
					[]any{[]any{exampleInclude}},
				),
				"unresolvedIncludes": documented(
					arrayDef(nameDef()), "Unresolved Includes",
					"Included topologies, at any depth, whose nodes are not in the document because the import could not "+
						"read them.",
					[]any{[]any{exampleInclude}},
				),
				"annotations": annotationsDef(),
				"warnings": documented(
					arrayDef(stringDef()), "Warnings", "Warnings from the import of the document.",
					[]any{[]any{exampleWarning()}},
				),
			},
		),
		"Source", "Where the document came from, and the warnings from its import.",
		[]any{exampleSource()},
	)
}

// annotationsDef builds the schema of the source annotations, bounded the way
// [Document.Validate] bounds them, except their total size, which JSON
// Schema cannot express.
func annotationsDef() map[string]any {
	key := stringDef()
	key["minLength"] = 1
	key["maxLength"] = MaxNameBytes
	key["pattern"] = `^[^\x00-\x1f\x7f]*\S[^\x00-\x1f\x7f]*$`

	return documented(
		map[string]any{
			keyType:                "object",
			"maxProperties":        MaxAnnotations,
			"propertyNames":        key,
			"additionalProperties": stringDef(),
		},
		"Annotations",
		fmt.Sprintf(
			"metadata.annotations of the source config at import time, without those of Builder (builder-*). They are "+
				"for display only, and a publish never writes them. At most %d, and %d KiB of keys and values in all.",
			MaxAnnotations, maxAnnotationKiB,
		),
		[]any{map[string]any{"topology": exampleTopology, "scenario": exampleScenarioName}},
	)
}

// iconKeyEnum returns the icon key enum, including the empty default.
func iconKeyEnum() []any {
	enum := make([]any, 0, len(iconKeys)+1)
	enum = append(enum, "")

	for _, key := range iconKeys {
		enum = append(enum, key)
	}

	return enum
}
