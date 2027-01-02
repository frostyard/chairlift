package sysupdate

import (
	"regexp"
	"strings"
	"time"
)

// DeploymentsPath is Snow's root-published snapshot, not live boot order.
const DeploymentsPath = "/run/snosi/deployments"

// Image is an installed deployment's recorded identity. An empty image slot
// can be distinguished from a present slot whose metadata was not available.
type Image struct {
	Present         bool
	Version, Digest string
}

// DeploymentSnapshot is one complete observation. Its zero value, or a
// failed parse, is not evidence of an empty previous deployment.
type DeploymentSnapshot struct {
	ReadAt                   time.Time
	Booted, Previous, Staged Image
	RollbackQueued           bool
	StagedLocked             bool
}

// OlderBuild compares known build times. The previous slot can hold a newer
// image after a rollback, so an occupied slot alone is not a reason to go back.
func OlderBuild(booted, other time.Time) bool {
	return !booted.IsZero() && !other.IsZero() && other.Before(booted)
}

var imageDigestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ValidImageDigest checks the wire grammar of a Snow manifest digest.
func ValidImageDigest(digest string) bool { return imageDigestPattern.MatchString(digest) }

// ParseDeployments accepts the complete key=value snapshot documented by
// Snosi. Unknown keys are ignored; a missing or ambiguous slot is not none.
func ParseDeployments(data []byte) (DeploymentSnapshot, bool) {
	keys := []string{"read_at", "booted_version", "booted_digest", "previous", "previous_version",
		"previous_digest", "staged", "staged_version", "staged_digest", "staged_locked", "rollback_queued"}
	fields := make(map[string]string, len(keys))
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		for _, known := range keys {
			if key == known {
				if _, duplicate := fields[key]; duplicate {
					return DeploymentSnapshot{}, false
				}
				fields[key] = value
				break
			}
		}
	}
	if len(fields) != len(keys) {
		return DeploymentSnapshot{}, false
	}
	readAt, err := time.Parse(time.RFC3339, fields["read_at"])
	if err != nil || !snapshotBool(fields["rollback_queued"]) || !snapshotBool(fields["staged_locked"]) {
		return DeploymentSnapshot{}, false
	}
	prev, prevOK := snapshotSlot(fields, "previous")
	staged, stagedOK := snapshotSlot(fields, "staged")
	queued := fields["rollback_queued"] == "true"
	if !prevOK || !stagedOK || (queued && !prev.Present) || (!staged.Present && fields["staged_locked"] == "true") {
		return DeploymentSnapshot{}, false
	}
	return DeploymentSnapshot{
		ReadAt: readAt, Booted: Image{Present: true, Version: fields["booted_version"], Digest: fields["booted_digest"]},
		Previous: prev, Staged: staged, RollbackQueued: queued, StagedLocked: fields["staged_locked"] == "true",
	}, true
}

func snapshotSlot(fields map[string]string, key string) (Image, bool) {
	v, d := fields[key+"_version"], fields[key+"_digest"]
	switch fields[key] {
	case "present":
		return Image{Present: true, Version: v, Digest: d}, true
	case "none":
		return Image{}, v == "" && d == ""
	default:
		return Image{}, false
	}
}

func snapshotBool(value string) bool { return value == "true" || value == "false" }
