// Package urn compares device and service types across their versions,
// the same way for a description and for a search.
package urn

import "strings"

// Serves says whether a type a device has serves for the one wanted: the
// same type at that version or a later one, since a later version does
// all an earlier one does. Only a URN that ends with a version has one;
// any other name serves for itself alone, which is the caller's to
// compare.
func Serves(has, wanted string) bool {
	hasKind, hasVersion, hasOK := versioned(has)
	wantedKind, wantedVersion, wantedOK := versioned(wanted)

	return hasOK && wantedOK && strings.EqualFold(hasKind, wantedKind) && hasVersion >= wantedVersion
}

const (
	scheme = "urn:"
	// maxVersion bounds a version read: past it is no version.
	maxVersion = 1 << 20
)

// versioned splits "urn:domain:service:kind:2" into what is ahead of its
// version, and the version, which is digits and nothing else.
func versioned(name string) (string, int, bool) {
	cut := strings.LastIndexByte(name, ':')
	if cut < len(scheme) || cut+1 == len(name) || !strings.EqualFold(name[:len(scheme)], scheme) {
		return "", 0, false
	}

	version := 0

	for _, digit := range name[cut+1:] {
		if digit < '0' || digit > '9' || version > maxVersion {
			return "", 0, false
		}

		version = version*10 + int(digit-'0') //nolint:mnd // decimal
	}

	return name[:cut], version, true
}
