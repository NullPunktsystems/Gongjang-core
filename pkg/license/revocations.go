package license

// DefaultRevokedLicenseIDs returns a fresh copy of the compiled-in offline
// revocation list (CRL). Because Nullpunkt desktop IDEs, CLIs, and servers
// never phone home in the background, revoking a leaked or abused offline
// license (including forever founder-tester gifts or Enterprise keys) is done
// by adding its exact license_id to defaultRevokedLicenseIDs and cutting a
// Gongjang-core patch release. Every binary built with that release or later
// rejects that exact license_id offline with CodeRevoked (ERR_REVOKED) without
// affecting any other license signed by the same key.
func DefaultRevokedLicenseIDs() map[string]string {
	out := make(map[string]string, len(defaultRevokedLicenseIDs))
	for id, reason := range defaultRevokedLicenseIDs {
		out[id] = reason
	}
	return out
}

// defaultRevokedLicenseIDs maps exact license_id values to a short audit reason.
//
// Example to revoke a specific tester gift or leaked key:
//
//	"lic_founder_tester_07": "revoked 2027-01-15: posted publicly",
var defaultRevokedLicenseIDs = map[string]string{}
