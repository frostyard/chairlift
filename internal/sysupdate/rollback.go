package sysupdate

// RollbackCandidate reports whether the inactive slot's version is a
// rollback target. Only an older version qualifies: after a stage the
// inactive slot holds the newer pending version, which is not a rollback.
// The 14-digit grammar makes lexicographic comparison numeric.
func RollbackCandidate(other, running string) (string, bool) {
	if !ValidVersion(other) || !ValidVersion(running) {
		return "", false
	}
	if other >= running {
		return "", false
	}
	return other, true
}
