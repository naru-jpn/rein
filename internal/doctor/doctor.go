// Package doctor performs read-only checks. It never starts a device agent.
package doctor

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/naru-jpn/rein/adb"
	"github.com/naru-jpn/rein/android"
	"github.com/naru-jpn/rein/internal/assets"
	"github.com/naru-jpn/rein/internal/setup"
	"github.com/naru-jpn/rein/ios"
)

type Check struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}
type Platform struct {
	Name   string  `json:"name"`
	Ready  bool    `json:"ready"`
	Checks []Check `json:"checks"`
}

func (p *Platform) add(status, msg, hint string) {
	p.Checks = append(p.Checks, Check{status, msg, hint})
}
func available(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func checkAndroid(ctx context.Context, client *adb.Client) Platform {
	p := Platform{Name: "Android"}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	devices, err := client.Devices(ctx)
	if err != nil {
		p.add("error", "Cannot query the ADB server: "+err.Error(), "Check ADB_SERVER_SOCKET or run adb start-server")
	} else {
		p.add("ok", "ADB server is running", "")
		if len(devices) == 0 {
			p.add("warning", "No Android devices connected", "Connect a device or start an emulator")
		}
		for _, d := range devices {
			if d.State == "device" {
				p.add("ok", d.Serial, "")
			} else {
				p.add("warning", d.Serial+" ("+d.State+")", "Check USB debugging and device authorization")
			}
		}
	}
	// Do not materialize the embedded APK during diagnosis.
	ready := len(assets.APK) > 0
	if !assets.Embedded || os.Getenv("REIN_ANDROID_AGENT_APK") != "" {
		path, e := android.FindAgentAPK("")
		ready = e == nil && available(path)
	}
	if ready {
		p.add("ok", "Android agent is available", "")
	} else {
		p.add("error", "Android agent is missing", "Check REIN_ANDROID_AGENT_APK or run make android-agent in a checkout")
	}
	p.Ready = ready && err == nil
	return p
}

func checkIOS(ctx context.Context) Platform {
	p := Platform{Name: "iOS"}
	if runtime.GOOS != "darwin" {
		p.add("error", "iOS requires macOS", "Use a Mac with Xcode")
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	v, err := setup.XcodeVersion(ctx)
	if err != nil {
		p.add("error", "Xcode is unavailable", err.Error())
		return p
	}
	p.add("ok", strings.ReplaceAll(v, "\n", " "), "")
	for _, kind := range []ios.Kind{ios.Simulator, ios.RealDevice} {
		hint := "rein setup ios"
		if kind == ios.RealDevice {
			hint += " --team <TEAM_ID>"
		}
		path, e := (ios.Xcodebuild{}).AgentPath(ctx, kind)
		if override := os.Getenv("REIN_IOS_XCTESTRUN"); override != "" {
			hint = "Check REIN_IOS_XCTESTRUN"
			if strings.Contains(path, "_iphoneos") && kind == ios.Simulator || strings.Contains(path, "_iphonesimulator") && kind == ios.RealDevice {
				path = ""
			}
		}
		if e == nil && available(path) {
			p.add("ok", string(kind)+" agent is available", "")
			p.Ready = true
		} else {
			p.add("warning", string(kind)+" agent is not configured", hint)
		}
	}
	devices, err := ios.Devices(ctx, nil)
	if err != nil {
		p.add("warning", fmt.Sprintf("Device discovery: %v", err), "Check Xcode and USB connectivity")
	}
	if len(devices) == 0 {
		p.add("warning", "No iOS devices connected", "Connect a device or boot a simulator")
	}
	for _, d := range devices {
		p.add("ok", d.UDID+" ("+string(d.Kind)+")", "")
	}
	return p
}

func Run(ctx context.Context, target string) []Platform {
	var result []Platform
	if target != "ios" {
		result = append(result, checkAndroid(ctx, &adb.Client{}))
	}
	if target == "ios" || target == "" && runtime.GOOS == "darwin" {
		result = append(result, checkIOS(ctx))
	}
	return result
}
