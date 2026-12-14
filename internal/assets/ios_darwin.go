//go:build embedded

package assets

import _ "embed"

//go:embed generated/ios-agent.zip
var IOS []byte
