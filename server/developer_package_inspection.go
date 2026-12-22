package main

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	packagePermitNet = 1 << 0 // ArcManifest.permissions ARC_PERMIT_NET (ABI 1.0)
)

type inspectedTarget struct {
	Architecture  string `json:"architecture"`
	Layout        string `json:"layout"`
	CodeBytes     uint32 `json:"code_bytes"`
	DataBytes     uint32 `json:"data_bytes"`
	BSSBytes      uint32 `json:"bss_bytes"`
	ResourceBytes uint32 `json:"resource_bytes"`
}

type inspectedWASM struct {
	Version   uint8  `json:"version"`
	Bytes     uint32 `json:"bytes"`
	RPCExport bool   `json:"rpc_export"`
}

type inspectedSessions struct {
	Capacity     uint8 `json:"max_players"`
	PlayerCreate bool  `json:"player_create"`
	Relay        bool  `json:"relay"`
	WASM         bool  `json:"wasm"`
}

type packageInspection struct {
	Schema        uint8              `json:"schema"`
	Format        string             `json:"format"`
	FormatVersion uint16             `json:"format_version"`
	NativeABI     string             `json:"native_abi"`
	APIMode       string             `json:"package_api_mode"`
	Signature     string             `json:"signature_verification"`
	Targets       []inspectedTarget  `json:"targets"`
	WASM          *inspectedWASM     `json:"wasm,omitempty"`
	Sessions      *inspectedSessions `json:"sessions_policy,omitempty"`
	// Required/optional hardware and display modes remain package declarations
	// under compatibility. This allowlist is likewise a declared OS policy,
	// not an observation of network use or permission granted by the Store.
	DeclaredHosts []string `json:"declared_network_hosts"`
}

func wasmExportShape(f api.FunctionDefinition, argTypes ...byte) bool {
	return f != nil && bytes.Equal(f.ParamTypes(), argTypes) &&
		bytes.Equal(f.ResultTypes(), []byte{api.ValueTypeI32})
}

// Compile the upload without instantiating or calling anything in it.
func inspectUploadedWASM(parent context.Context, code []byte) (*inspectedWASM, error) {
	if !allowedServiceWASM(code) {
		return nil, buildCompatibilityError("Unsupported WASM server module layout or dependencies.")
	}
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(4))
	defer rt.Close(context.Background())
	compiled, err := rt.CompileModule(ctx, code)
	if err != nil {
		return nil, buildCompatibilityError("WASM server module could not be validated.")
	}
	defer compiled.Close(context.Background())
	exports := compiled.ExportedFunctions()
	if compiled.ExportedMemories()["memory"] == nil || !wasmExportShape(exports["arc_buffer"]) ||
		!wasmExportShape(exports["arc_event"], api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32) {
		return nil, buildCompatibilityError("WASM server module is missing the required memory, arc_buffer or arc_event interface.")
	}
	calls := exports["arc_cloud_rpc"]
	if calls != nil && (!wasmExportShape(calls, api.ValueTypeI32, api.ValueTypeI32) ||
		!wasmExportShape(exports["arc_cloud_buffer"]) || !wasmExportShape(exports["arc_cloud_size"])) {
		return nil, buildCompatibilityError("Invalid WASM export signature for arc_cloud_rpc.")
	}
	return &inspectedWASM{Version: 1, Bytes: uint32(len(code)), RPCExport: calls != nil}, nil
}

// Domain tokens can be read from the signed header, but machine-code
// behavior and a developer's intent cannot be deduced from them.
var declaredHostToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

func inspectDeclaredHosts(field []byte, uses uint32) ([]string, error) {
	n := bytes.IndexByte(field, 0)
	if n < 0 || len(bytes.Trim(field[n:], "\x00")) != 0 {
		return nil, buildCompatibilityError("Invalid package network host allowlist.")
	}
	hosts := []string{}
	if n == 0 {
		return hosts, nil
	}
	if uses&packagePermitNet == 0 {
		return nil, buildCompatibilityError("Package declares network hosts without the Wi-Fi capability.")
	}
	for _, host := range strings.Split(string(field[:n]), ",") {
		if !declaredHostToken.MatchString(host) {
			return nil, buildCompatibilityError("Invalid package network host: use comma-separated host names, not URLs or wildcards.")
		}
		hosts = append(hosts, host)
	}
	return hosts, nil
}

// inspectNewBuildUpload calls this only after checking the base container,
// manifest, segment bounds, signed compatibility record and trailer.
func inspectUploadedPackage(ctx context.Context, blob []byte, p developerPackage) (*packageInspection, error) {
	const manifest, table, segment = 28, 28 + abiManifestBytes, 32
	report := &packageInspection{Schema: 1, Format: "ACL0", FormatVersion: le.Uint16(blob[4:]), Signature: "envelope_only",
		APIMode: "native"}
	count := int(le.Uint32(blob[20:]))
	end := table + count*segment
	for i := 0; i < count; i++ {
		s := blob[table+i*segment : table+(i+1)*segment]
		start, text, data := int(le.Uint32(s[8:])), le.Uint32(s[12:]), le.Uint32(s[16:])
		bss, entry, relocs := le.Uint32(s[20:]), le.Uint32(s[24:]), le.Uint32(s[28:])
		end = (start + int(text) + int(data) + int(relocs)*4 + 3) &^ 3
		if s[1] != 0 || s[2] != 0 {
			return nil, buildCompatibilityError("Invalid reserved bytes in a package segment.")
		}
		if s[0] == 128 {
			if s[3] != 0 {
				return nil, buildCompatibilityError("WASM server segment cannot use native resource flags.")
			}
			var err error
			report.WASM, err = inspectUploadedWASM(ctx, blob[start:start+int(text)])
			if err != nil {
				return nil, err
			}
			continue
		}
		report.NativeABI = fmt.Sprintf("%d.%d", le.Uint16(s[4:]), le.Uint16(s[6:]))
		target := inspectedTarget{Architecture: map[byte]string{1: "esp32", 2: "esp32s3", 3: "riscv32"}[s[0]],
			Layout: "ram", CodeBytes: text, DataBytes: data, BSSBytes: bss}
		if text&3 != 0 || uint64(data)+uint64(bss)+4 > 1<<32-1 {
			return nil, buildCompatibilityError("Invalid native code alignment or static memory size.")
		}
		switch s[3] {
		case 0:
		case 1, 3:
			at := start + int(text)
			if data < 16 || string(blob[at:at+4]) != "XIP2" {
				return nil, buildCompatibilityError("Native flash/resource segment is missing its XIP2 header.")
			}
			writable, resources, ramOffset := le.Uint32(blob[at+4:]), le.Uint32(blob[at+8:]), le.Uint32(blob[at+12:])
			if ramOffset < 16 || resources > ramOffset-16 || ramOffset > writable || writable > data || ramOffset&15 != 0 || writable&7 != 0 {
				return nil, buildCompatibilityError("Invalid native flash/resource bounds.")
			}
			if s[3] == 1 {
				if entry&3 != 0 {
					return nil, buildCompatibilityError("Invalid flash-mapped native entry alignment.")
				}
				target.Layout = "flash_mappable"
			} else {
				target.Layout = "streamed_resources"
			}
			target.ResourceBytes = resources
		default:
			return nil, buildCompatibilityError("Unknown native segment resource mode.")
		}
		report.Targets = append(report.Targets, target)
	}
	if len(blob)-end == 200 {
		report.Signature = "embedded_key_verified"
	}
	meta := blob[manifest : manifest+abiManifestBytes]
	permits := le.Uint32(meta[abiPermissionsAt:])
	if report.WASM != nil && (p.policy == 0 || p.policy&4 == 0) {
		return nil, buildCompatibilityError("Package WASM segment needs a Sessions policy with a WASM server.")
	}
	if p.policy != 0 && !manifestLists(meta, abiInterfaceOnline) {
		return nil, buildCompatibilityError("Package Sessions policy needs the online interface in its manifest.")
	}
	if p.policy != 0 {
		report.Sessions = &inspectedSessions{Capacity: uint8(p.policy >> 8), PlayerCreate: p.policy&1 != 0,
			Relay: p.policy&2 != 0, WASM: p.policy&4 != 0}
	}
	var err error
	report.DeclaredHosts, err = inspectDeclaredHosts(meta[abiHostsAt:abiHostsAt+64], permits)
	if err != nil {
		return nil, err
	}
	return report, nil
}
