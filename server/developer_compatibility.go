package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
)

// ABI 1.0 packages (Arclet os/abi-1.0.md): format 1, a 356-byte signed manifest that
// holds everything a console admits a package by. Keep in lockstep with the Store
// publisher (tools/build_compatibility.py) and the SDK (sdk/tools/arclet_compat).
const (
	abiPackageFormat    = 1
	abiManifestBytes    = 356
	abiIDAt             = 152
	abiAuthorAt         = 260
	abiHostsAt          = 292
	abiPermissionsAt    = 52
	abiInterfaceCountAt = 43
	abiInterfacesAt     = 72
	abiMaxInterfaces    = 20
	abiRequired         = 0x8000
	abiInterfaceOnline  = 12
	abiInterfaceR3D     = 16
	abiNative           = 1 // segment abi_major 1, abi_minor 0 as le.Uint32
)

// ArcManifest.permissions, in bit order: the names the review record and the Cloud Data
// queries use.
var abiPermissions = []string{"net", "cloud-database", "cloud-files"}

type buildCompatibility struct {
	SDKVersion  string   `json:"sdk_version"`
	MinSystem   string   `json:"min_system"`
	Floor       string   `json:"min_system_floor"`
	Permissions []string `json:"permissions"`
	Manifest    string   `json:"manifest"` // hex of the signed ArcManifest
}

func maskNames(mask uint32, names []string) []string {
	out := []string{}
	for i, name := range names {
		if mask&(1<<i) != 0 {
			out = append(out, name)
		}
	}
	return out
}

func (c *buildCompatibility) permits(name string) bool {
	for _, p := range c.Permissions {
		if p == name {
			return true
		}
	}
	return false
}

type buildCompatibilityError string

func (e buildCompatibilityError) Error() string {
	return string(e) + " Rebuild with the current pinned Arclet SDK and upload the new .arc."
}

// SDK 0.2.0 brings ABI 1.0; every older SDK built pre-release packages that Arclet OS
// 0.2.0 refuses to start.
const currentGameSDK = "0.2.0"

var supportedBuildSDK = map[string]struct{ floor uint32 }{
	"0.2.1":        {2 << 8}, // Same ABI and OS floor, updated host tools.
	currentGameSDK: {2 << 8}, // Arclet OS 0.2.0
}

const currentGameSDKRequired buildCompatibilityError = "New uploads and build releases require Arclet SDK 0.2.0 or 0.2.1."
const preReleasePackage buildCompatibilityError = "This package was built for a pre-release Arclet ABI (before 1.0)."
const missingCompatibility buildCompatibilityError = "Missing build compatibility metadata (minimum OS, SDK version, and capabilities)."

func acceptedGameSDK(sdk string) bool {
	_, ok := supportedBuildSDK[sdk]
	return ok
}

func gameSDKSupportsFiles(sdk string) bool { return acceptedGameSDK(sdk) }

func manifestLists(meta []byte, id uint16) bool {
	count := int(meta[abiInterfaceCountAt])
	for i := 0; i < count && i < abiMaxInterfaces; i++ {
		if le.Uint16(meta[abiInterfacesAt+4*i:])&^abiRequired == id {
			return true
		}
	}
	return false
}

func readBuildCompatibility(blob []byte, end int, manifest []byte, abi uint32) (*buildCompatibility, error) {
	if len(manifest) != abiManifestBytes {
		return nil, buildCompatibilityError("Invalid package manifest.")
	}
	if abi != abiNative {
		return nil, preReleasePackage
	}
	s0, s1, s2 := le.Uint16(manifest[16:]), le.Uint16(manifest[18:]), le.Uint16(manifest[20:])
	sdk := fmt.Sprintf("%d.%d.%d", s0, s1, s2)
	minimum := uint32(manifest[22])<<16 | uint32(manifest[23])<<8 | uint32(manifest[24])
	floor := uint32(manifest[25])<<16 | uint32(manifest[26])<<8 | uint32(manifest[27])
	if s0|s1|s2 == 0 {
		return nil, buildCompatibilityError("Missing or invalid pinned SDK version.")
	}
	supported, ok := supportedBuildSDK[sdk]
	if !ok {
		return nil, buildCompatibilityError("Unsupported pinned SDK version: " + sdk + ".")
	}
	if minimum == 0 || minimum < floor {
		return nil, buildCompatibilityError("Invalid minimum Arclet OS version or compatibility floor.")
	}
	if floor < supported.floor {
		return nil, buildCompatibilityError("Minimum Arclet OS compatibility floor is too low for the pinned SDK version.")
	}
	if manifest[abiInterfaceCountAt] > abiMaxInterfaces {
		return nil, buildCompatibilityError("Invalid interface list in the package manifest.")
	}
	permits := le.Uint32(manifest[abiPermissionsAt:])
	if permits&^7 != 0 {
		return nil, buildCompatibilityError("Unknown permission in the package manifest.")
	}
	trailer := blob[end:]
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
	text := func(v uint32) string { return fmt.Sprintf("%d.%d.%d", v>>16, v>>8&255, v&255) }
	return &buildCompatibility{SDKVersion: sdk, MinSystem: text(minimum), Floor: text(floor),
		Permissions: maskNames(permits, abiPermissions), Manifest: hex.EncodeToString(manifest)}, nil
}
