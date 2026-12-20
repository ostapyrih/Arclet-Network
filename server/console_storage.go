package main

// Only sampled by an authenticated device sync; a mounted but unreadable
// filesystem has state "unknown", not zero free bytes. Capacity is filesystem
// space, independent of the runtime's usable executable/ROM size.
type companionVolume struct {
	State string `json:"state"`
	Total *int64 `json:"total,omitempty"`
	Free  *int64 `json:"free,omitempty"`
}

type companionStorage struct {
	Internal *companionVolume `json:"internal"`
	SD       *companionVolume `json:"sd"`
}

func validCompanionVolume(v *companionVolume, sd bool) bool {
	if v == nil {
		return false
	}
	switch v.State {
	case "mounted":
		return v.Free != nil && v.Total != nil && *v.Total > 0 && *v.Total <= (1<<53)-1 && *v.Free >= 0 && *v.Free <= *v.Total
	case "unavailable", "unknown", "needs_format":
		return (sd || v.State != "needs_format") && v.Total == nil && v.Free == nil
	}
	return false
}
func (s *companionStorage) valid() bool {
	return s == nil || (validCompanionVolume(s.Internal, false) && validCompanionVolume(s.SD, true))
}
