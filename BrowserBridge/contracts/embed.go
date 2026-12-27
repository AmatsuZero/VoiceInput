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
