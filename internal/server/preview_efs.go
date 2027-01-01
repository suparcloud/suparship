package server

import (
	"fmt"
	"regexp"
	"strings"
)

var efsHandle = regexp.MustCompile("^fs-[0-9a-f]+::fsap-[0-9a-f]+$")

// The CSI driver supports both legacy and explicitly typed EFS handles.
// Keep the empty mount path mandatory to avoid widening a subdirectory mount.
func parseEFSAccessPoint(handle string) (string, string, error) {
	handle = strings.TrimPrefix(handle, "efs:")
	if !efsHandle.MatchString(handle) {
		return "", "", fmt.Errorf("source requires an EFS access point with no mount subpath")
	}
	fs, id, _ := strings.Cut(handle, "::")
	return fs, id, nil
}
