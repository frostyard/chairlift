package problems

import (
	"iter"
	"slices"
	"time"
)

// localCrashItem builds a local-only card from the remaining members, in
// newest-first order. The folders are for display only, never for identity.
func localCrashItem(id string, members []Item) Item {
	latest := members[0]
	it := Item{
		ID: id, Origin: OriginUserCrash, Kind: KindCrash, KnownKind: true,
		Fields: latest.Fields, Envelope: latest.Envelope, Week: latest.Week, WeekValid: latest.WeekValid,
		FirstSeen: latest.FirstSeen, LastSeen: latest.LastSeen,
		crashMembers: members, localSignal: latest.localSignal,
	}
	if len(members) == 1 {
		it.Local.ExePath = latest.Local.ExePath
	}
	for _, member := range members {
		it.Count += member.Count
		if member.FirstSeen.Before(it.FirstSeen) {
			it.FirstSeen = member.FirstSeen
		}
		it.Local.CrashFolders = append(it.Local.CrashFolders, member.Local.CrashFolders...)
	}
	slices.Sort(it.Local.CrashFolders)
	it.Local.CrashFolders = slices.Compact(it.Local.CrashFolders)
	return it
}

// LocalCrashGroup reports whether the card groups local crashes by program
// name and signal, even if it currently has only one member.
func (it Item) LocalCrashGroup() bool { return len(it.crashMembers) != 0 }

// CrashSignalText returns the local signal label, or the existing v1
// signal text for a crash that isn't grouped by program name.
func (it Item) CrashSignalText() string {
	if it.localSignal != "" {
		return it.localSignal
	}
	return it.ValidString("signal")
}

// DismissalTargets yields the IDs to persist and their latest displayed
// occurrences. A local crash card persists its full-path member IDs, not
// its display ID, so a different folder is not dismissed by association.
func (it Item) DismissalTargets() iter.Seq2[string, time.Time] {
	return func(yield func(string, time.Time) bool) {
		if !it.LocalCrashGroup() {
			yield(it.ID, it.LastSeen)
			return
		}
		for _, member := range it.crashMembers {
			if !yield(member.ID, member.LastSeen) {
				return
			}
		}
	}
}

// SameDismissalTarget checks both the card and the members the user saw.
// Two snapshots can have the same card count and newest crash but differ
// in which folders are represented.
func (it Item) SameDismissalTarget(other Item) bool {
	same := func(a, b Item) bool {
		return a.ID == b.ID && a.LastSeen.Equal(b.LastSeen) && a.Count == b.Count
	}
	return same(it, other) && slices.EqualFunc(it.crashMembers, other.crashMembers, same)
}
