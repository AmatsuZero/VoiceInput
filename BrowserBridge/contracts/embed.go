package contracts

import _ "embed"

// ProtocolV1SchemaJSON is the canonical Wire Protocol v1.0 JSON Schema.
//
//go:embed protocol.v1.schema.json
var ProtocolV1SchemaJSON []byte

// RiskRulesV1JSON is the default externalizable high-risk semantic & takeover rule table.
//
//go:embed risk-rules.v1.json
var RiskRulesV1JSON []byte

// AppCatalogV1JSON is the built-in declarative desktop application catalog.
//
//go:embed app-catalog.v1.json
var AppCatalogV1JSON []byte

// AppPoliciesV1JSON is the built-in Per-App tool allowlist, env override, and undo/preview policy table.
//
//go:embed app-policies.v1.json
var AppPoliciesV1JSON []byte
