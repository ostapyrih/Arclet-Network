package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
)

const compatibilityBytes = 60

type buildCapabilities struct {
	Buttons  []string `json:"buttons"`
	Features []string `json:"features"`
	Axes     uint8    `json:"axes"`
}

type buildCompatibility struct {
	SDKVersion string            `json:"sdk_version"`
	MinSystem  string            `json:"min_system"`
	Floor      string            `json:"min_system_floor"`
	Display    []string          `json:"display"`
	Requires   buildCapabilities `json:"requires"`
	Uses       buildCapabilities `json:"uses"`
}

var compatButtons = []string{"up", "down", "left", "right", "a", "b", "x", "y", "l1", "r1", "l2", "r2", "start", "select", "l3", "r3"}
var compatFeatures = []string{"audio", "net", "sd", "rumble", "local", "match", "server", "world", "sessions", "cloud-database", "cloud-files", "3d"}
var compatDisplays = []string{"mono", "color"}

func maskNames(mask uint32, names []string) []string {
	result := make([]string, 0, len(names))
	for bit, name := range names {
		if mask&(1<<bit) != 0 {
			result = append(result, name)
		}
	}
	return result
}
func versionTuple(raw []byte, maximum uint16) (string, uint64, bool) {
	a, b, c := le.Uint16(raw), le.Uint16(raw[2:]), le.Uint16(raw[4:])
	if a > maximum || b > maximum || c > maximum || a == 0 && b == 0 && c == 0 {
		return "", 0, false
	}
	return fmt.Sprintf("%d.%d.%d", a, b, c), uint64(a)<<32 | uint64(b)<<16 | uint64(c), true
}

type buildCompatibilityError string

func (e buildCompatibilityError) Error() string {
	return string(e) + " Rebuild with the current pinned Arclet SDK and upload the new .arc."
}

const currentGameSDK = "0.1.6"
const cloudFilesSDK = "0.1.7"
const runtimeGameSDK = "0.1.8"
const sessionsGameSDK = "0.1.9"

// SDK 0.1.10 brings the frame API: native ABI 0.2, which runs only on Arclet OS 0.1.52+.
const frameGameSDK = "0.1.10"

// SDK 0.1.11 moves 3D into a render3d driver: native ABI 0.3, Arclet OS 0.1.54+.
const renderGameSDK = "0.1.11"

// SDK 0.1.12 fixes packing 3D games; the same ABI 0.3 and OS floor as 0.1.11.
const render3DGameSDK = "0.1.12"
const render3DFeatureBit = uint32(1 << 11)
const cloudFilesFeatureBit = uint32(1 << 10)
const cloudFilesOSFloor = uint64(1<<16 | 48)
const cloudDatabaseFeatureBit = uint32(1 << 9)
const cloudDatabaseOSFloor = uint64(1<<16 | 43)
const currentGameSDKRequired buildCompatibilityError = "New uploads and build releases require Arclet SDK " + currentGameSDK + ", " + cloudFilesSDK + ", " + runtimeGameSDK + ", " + sessionsGameSDK + ", " + frameGameSDK + ", " + renderGameSDK + " or " + render3DGameSDK + "."

func acceptedGameSDK(sdk string) bool {
	return sdk == currentGameSDK || gameSDKSupportsFiles(sdk)
}

func gameSDKSupportsFiles(sdk string) bool {
	return sdk == cloudFilesSDK || sdk == runtimeGameSDK || sdk == sessionsGameSDK || sdk == frameGameSDK || sdk == renderGameSDK || sdk == render3DGameSDK
}

const missingCompatibility buildCompatibilityError = "Missing build compatibility metadata (minimum OS, SDK version, and capabilities)."

// Keep in lockstep with the Store publisher's independently checked SDK
// registry. This records a supported payload contract, not compiler identity.
var supportedBuildSDK = map[string]struct {
	floor uint64
	abi   uint32
}{
	"0.1.2":         {1<<16 | 36, 1 << 16}, // Read-only validation of retained, digest-addressed packages.
	"0.1.3":         {1<<16 | 36, 1 << 16}, // Already-published artifacts remain readable, not uploadable.
	currentGameSDK:  {1<<16 | 36, 1 << 16},
	cloudFilesSDK:   {1<<16 | 36, 1 << 16},
	runtimeGameSDK:  {1<<16 | 36, 1 << 16},
	sessionsGameSDK: {1<<16 | 36, 1 << 16},
	frameGameSDK:    {1<<16 | 52, 2 << 16}, // ABI 0.2
	renderGameSDK:   {1<<16 | 54, 3 << 16}, // ABI 0.3
	render3DGameSDK: {1<<16 | 54, 3 << 16}, // ABI 0.3
}

func readBuildCompatibility(blob []byte, end int, manifest []byte, abi uint32) (*buildCompatibility, error) {
	// Developer packager appends ACMP after the last aligned native/WASM segment.
	// Legacy callers may still inspect packages with no record.
	rest := blob[end:]
	if len(rest) < 4 || string(rest[:4]) != "ACMP" {
		return nil, nil
	}
	if len(rest) < compatibilityBytes || le.Uint16(rest[4:]) != 1 || le.Uint16(rest[6:]) != compatibilityBytes {
		return nil, buildCompatibilityError("Invalid build compatibility record.")
	}
	sdk, _, ok := versionTuple(rest[8:14], 65535)
	if !ok {
		return nil, buildCompatibilityError("Missing or invalid pinned SDK version.")
	}
	minimum, minimumInt, ok := versionTuple(rest[14:20], 255)
	if !ok {
		return nil, buildCompatibilityError("Missing or invalid minimum Arclet OS version.")
	}
	floor, floorInt, ok := versionTuple(rest[20:26], 255)
	flags := le.Uint16(rest[26:28])
	if !ok || minimumInt < floorInt || flags > 1 || (flags == 1) != (minimumInt > floorInt) {
		return nil, buildCompatibilityError("Invalid minimum Arclet OS version or compatibility floor.")
	}
	supported, ok := supportedBuildSDK[sdk]
	if !ok {
		return nil, buildCompatibilityError("Unsupported pinned SDK version: " + sdk + ".")
	}
	if abi != supported.abi {
		return nil, buildCompatibilityError("Package ABI does not match the pinned SDK version.")
	}
	if floorInt < supported.floor {
		return nil, buildCompatibilityError("Minimum Arclet OS compatibility floor is too low for the pinned SDK version.")
	}
	mode := manifest[13]
	aReq, aUse := manifest[14], manifest[15]
	bReq, bUse := le.Uint32(manifest[16:]), le.Uint32(manifest[20:])
	fReq, fUse := le.Uint32(manifest[24:]), le.Uint32(manifest[28:])
	if fUse&cloudDatabaseFeatureBit != 0 && (!acceptedGameSDK(sdk) || floorInt < cloudDatabaseOSFloor) {
		return nil, buildCompatibilityError("Cloud Data Database requires SDK 0.1.6 and an Arclet OS compatibility floor of at least 0.1.43.")
	}
	if fUse&cloudFilesFeatureBit != 0 && (!gameSDKSupportsFiles(sdk) || floorInt < cloudFilesOSFloor) {
		return nil, buildCompatibilityError("Cloud Data Files requires SDK 0.1.7 and an Arclet OS compatibility floor of at least 0.1.48.")
	}
	if fUse&render3DFeatureBit != 0 && (sdk != renderGameSDK && sdk != render3DGameSDK || mode&2 == 0) {
		return nil, buildCompatibilityError("3D requires SDK 0.1.11 or 0.1.12 and a colour display.")
	}
	if mode == 0 || mode&^3 != 0 || aReq != 0 && aReq != 2 && aReq != 4 || bReq&^0xffff != 0 || fReq&^0xfff != 0 {
		return nil, buildCompatibilityError("Invalid required capabilities (display, axes, buttons or features).")
	}
	if aUse < aReq || aUse != 0 && aUse != 2 && aUse != 4 || bUse&^0xffff != 0 || fUse&^0xfff != 0 || bReq&^bUse != 0 || fReq&^fUse != 0 {
		return nil, buildCompatibilityError("Invalid optional capabilities (axes, buttons or features).")
	}
	sum := sha256.Sum256(blob[:end+28])
	if !bytes.Equal(sum[:], rest[28:60]) {
		return nil, buildCompatibilityError("Build compatibility does not match the package bytes.")
	}
	trailer := rest[compatibilityBytes:]
	signed := len(trailer) == 72 && string(trailer[:4]) == "ARSG"
	certified := len(trailer) == 200 && string(trailer[:4]) == "ARCC" && string(trailer[128:132]) == "ARSG"
	if !signed && !certified {
		return nil, buildCompatibilityError("Missing or invalid package signature envelope.")
	}
	// Verify consistency when a signer public key is embedded. The account,
	// reviewer and release key remain separate authorization gates.
	if certified {
		pub := ed25519.PublicKey(trailer[8:40])
		if !bytes.Equal(pub[:4], trailer[132:136]) || !ed25519.Verify(pub, blob[:len(blob)-72], trailer[136:]) {
			return nil, buildCompatibilityError("Package signature does not match the uploaded build.")
		}
	}
	// The catalog publisher emits additional optional axes, not a second
	// copy of already required axes. Preserve the existing reviewed records.
	var optionalAxes uint8
	if aUse > aReq {
		optionalAxes = aUse
	}
	return &buildCompatibility{SDKVersion: sdk, MinSystem: minimum, Floor: floor, Display: maskNames(uint32(mode), compatDisplays),
		Requires: buildCapabilities{Buttons: maskNames(bReq, compatButtons), Features: maskNames(fReq, compatFeatures), Axes: aReq},
		Uses:     buildCapabilities{Buttons: maskNames(bUse&^bReq, compatButtons), Features: maskNames(fUse&^fReq, compatFeatures), Axes: optionalAxes},
	}, nil
}
