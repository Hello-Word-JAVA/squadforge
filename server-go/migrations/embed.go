package migrations

import _ "embed"

//go:embed autowonder-schema.sql
var CanonicalMySQLSchema string

//go:embed autowonder-community-templates.sql
var CommunityTemplatesSQL string
