//go:build embedded

package assets

import _ "embed"

const Embedded = true

//go:embed generated/android-agent.apk
var APK []byte
