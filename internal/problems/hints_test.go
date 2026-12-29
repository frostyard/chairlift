package problems

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/frostyard/chairlift/internal/selfreport"
)

// hintedEnums are the fields whose every v1 enum value needs a hint: S1
// result, S2 error_class, S3 how, S4 outcome and error_class, S5 outcome and
// tpm_rc, S6 subsystem, S7 signal, S8 class.
var hintedEnums = []struct{ kind, field string }{
	{KindUnitFailed, "result"},
	{KindUpdateStageFailed, "error_class"},
	{KindBootedOlderImage, "how"},
	{KindSysextUpdateFailed, "outcome"},
	{KindSysextUpdateFailed, "error_class"},
	{KindTPMUnlock, "outcome"},
	{KindTPMUnlock, "tpm_rc"},
	{KindIntegrityError, "subsystem"},
	{KindCrash, "signal"},
	{KindAppProblem, "class"},
}

// TestEveryEnumValueHasAHint parses the enums out of the vendored v1.json
// and fails when a value has no hint, or a hint names a value that the
// schema does not have.
func TestEveryEnumValueHasAHint(t *testing.T) {
	v := loadSchema(t)
	want := map[string]bool{}
	for _, e := range hintedEnums {
		for _, value := range schemaEnum(t, v, e.kind, e.field) {
			key := e.kind + "." + e.field + "=" + value
			want[key] = true
			if strings.TrimSpace(valueHints[key]) == "" {
				t.Errorf("no hint for %s", key)
			}
		}
	}
	for key := range valueHints {
		if !want[key] {
			t.Errorf("hint %s names no v1 enum value", key)
		}
	}
	for _, kind := range Kinds {
		if strings.TrimSpace(kindHints[kind]) == "" || strings.TrimSpace(kindTitles[kind]) == "" {
			t.Errorf("kind %s has no hint or title", kind)
		}
		if _, ok := hintFields[kind]; !ok && kind != KindCount {
			t.Errorf("kind %s names no hinted field", kind)
		}
	}
}

// firstWaveCodes are the first-wave codes of plan T857.
var firstWaveCodes = []string{
	"store.migrate_failed", "sync.apply_failed", "mime.parse_failed", "secrets.unseal_failed",
	"bridge.socket_lost", "merge.failed", "vault.write_failed", "watch.overflow_rescan",
	"sync.protocol_error", "extract.failed", "render.too_large", "lock.held", "blobs.sweep_failed",
}

// TestEveryKnownCodeHasAHint requires a hint for each of ChairLift's own
// codes and each first-wave code, and that every hinted code is valid.
func TestEveryKnownCodeHasAHint(t *testing.T) {
	codes := append(append([]string(nil), selfreport.Codes...), firstWaveCodes...)
	for _, code := range codes {
		if strings.TrimSpace(codeHints[code]) == "" {
			t.Errorf("no hint for code %s", code)
		}
	}
	if got := KnownCodes(); len(got) != len(codes) {
		t.Errorf("KnownCodes() = %d codes, want %d", len(got), len(codes))
	}
	for _, code := range KnownCodes() {
		if !ValidCode(code) {
			t.Errorf("hinted code %q fails the v1 code pattern", code)
		}
	}
}

func appItemFor(class, code string) Item {
	fields := []Field{
		{Name: "app_id", Display: "org.frostyard.Frostmail", Value: "org.frostyard.Frostmail", Valid: true},
		{Name: "class", Display: class, Value: class, Valid: true},
	}
	if code != "" {
		fields = append(fields, Field{Name: "code", Display: code, Value: code, Valid: true})
	}
	return Item{Kind: KindAppProblem, KnownKind: true, Fields: fields}
}

func TestHintOfAppCodes(t *testing.T) {
	known := Hint(appItemFor("error", "store.migrate_failed"))
	if !strings.Contains(known, codeHints["store.migrate_failed"]) || !strings.Contains(known, valueHints["app_problem.class=error"]) {
		t.Errorf("known code hint = %q", known)
	}
	unknown := Hint(appItemFor("error", "made.up_code"))
	if unknown != kindHints[KindAppProblem]+" "+valueHints["app_problem.class=error"] {
		t.Errorf("unknown code hint = %q, want the generic hint of class error", unknown)
	}
	panicHint := Hint(appItemFor("panic", ""))
	if panicHint != kindHints[KindAppProblem]+" "+valueHints["app_problem.class=panic"] {
		t.Errorf("panic hint = %q", panicHint)
	}
}

func TestHintOfSystemKinds(t *testing.T) {
	file := fixtureSystem(t)
	sysext := itemByID(t, file.Items, "192ac23ef1369eed")
	if got := Hint(sysext); !strings.Contains(got, valueHints["sysext_update_failed.outcome=failed"]) ||
		!strings.Contains(got, valueHints["sysext_update_failed.error_class=network"]) {
		t.Errorf("sysext hint = %q", got)
	}
	tpm := itemByID(t, file.Items, "955a8fafd851cd82")
	if got := Hint(tpm); !strings.Contains(got, valueHints["tpm_unlock.tpm_rc=PCR_CHANGED"]) {
		t.Errorf("tpm hint = %q", got)
	}
	// A field that failed its rule gives no value hint.
	forged := ParseSystem([]byte(systemDoc(problemJSON("00000000000000aa", KindCrash, `{"exe": "x", "signal": "SIGKILL"}`)))).Items[0]
	if got := Hint(forged); got != kindHints[KindCrash] {
		t.Errorf("forged hint = %q", got)
	}
	if Hint(Item{Kind: "x", KnownKind: false}) != unknownKindHint {
		t.Error("unknown kind hint")
	}
}

func TestStorageProblemHintsDescribeTheRecord(t *testing.T) {
	for _, tt := range []struct{ subsystem, want string }{
		{"composefs", "The record names composefs, which is used for the system image."},
		{"fs-verity", "The record names file verification (fs-verity)."},
		{"dm-verity", "The record names block verification (dm-verity)."},
		{"other", "The record does not name a verification subsystem."},
	} {
		t.Run(tt.subsystem, func(t *testing.T) {
			record := problemJSON("00000000000000aa", KindIntegrityError, `{"subsystem":"`+tt.subsystem+`","count":"1"}`)
			item := ParseSystem([]byte(systemDoc(record))).Items[0]
			want := "The kernel reported a problem reading or checking stored data. " + tt.want
			if got := Hint(item); got != want {
				t.Errorf("Hint() = %q, want %q", got, want)
			}
		})
	}
}

func TestTitles(t *testing.T) {
	file := fixtureSystem(t)
	want := map[string]string{
		"2b4cfb6309b48807": "The computer started an older system version",
		"27d5ac0722e592bf": "A system service failed",
		"955a8fafd851cd82": "The disk needed extra steps to unlock",
		"b9022b0f28891801": "A storage problem was reported",
		"2b32f07ed829da93": "An app reported a problem",
		"2d92745c3c95a97f": "Frostmail reported an error",
		"658d8b6145a2afc2": "A program stopped unexpectedly",
		"7353e332c0c70754": "gnome-shell stopped unexpectedly",
		"8d1b483b03cda85a": "An update could not be prepared",
		"061b613f82107709": "A system feature could not be updated",
	}
	for id, title := range want {
		if got := Title(itemByID(t, file.Items, id)); got != title {
			t.Errorf("Title(%s) = %q, want %q", id, got, title)
		}
	}
	count := Item{Kind: KindCount, KnownKind: true}
	if Title(count) != "A usage count was recorded" {
		t.Errorf("count title = %q", Title(count))
	}
	offList := appItemFor("panic", "")
	offList.Fields[0].Valid = false
	if Title(offList) != "An app reported a problem" {
		t.Errorf("title of an app off the list = %q", Title(offList))
	}
	for id, name := range appNames {
		if AppName(id) != name || name == "" {
			t.Errorf("AppName(%s) = %q", id, AppName(id))
		}
	}
}

func TestProblemTitlesUseTheDisplayNameWithoutChangingRecordedIdentity(t *testing.T) {
	app := appItemFor("error", selfreport.CodeConfigLoadFailed)
	app.Fields[0].Value, app.Fields[0].Display = selfreport.AppID, selfreport.AppID
	if got := Title(app); got != "Snow Manager reported an error" {
		t.Errorf("app problem title = %q", got)
	}
	if got := DiagnosticTitle(app); got != "ChairLift reported an error" {
		t.Errorf("app diagnostic title = %q", got)
	}
	if hint := Hint(app); !strings.Contains(hint, "start Snow Manager again") {
		t.Errorf("app problem hint = %q", hint)
	}
	crash := Item{Kind: KindCrash, KnownKind: true, Fields: []Field{{Name: "exe", Display: "chairlift"}}}
	if got := Title(crash); got != "Snow Manager stopped unexpectedly" {
		t.Errorf("crash title = %q", got)
	}
	if got := ProgramName(crash); got != "chairlift" {
		t.Errorf("recorded program name = %q", got)
	}
}

// retiredAppIDs are the allowlisted v1 app IDs that deliberately have no
// display name: the app is retired, so its old records keep the generic App
// Problem title and hint. Keep this list explicit; do not drop coverage.
var retiredAppIDs = []string{"org.frostyard.pilothouse", "org.frostyard.Frostread"}

// TestAllowlistAppNamesCoverOnlyActiveApps requires every allowlisted app ID
// to have a non-empty display name, except the retired ones, which must have
// none, and every display name to belong to an allowlisted ID.
func TestAllowlistAppNamesCoverOnlyActiveApps(t *testing.T) {
	retired := map[string]bool{}
	for _, id := range retiredAppIDs {
		retired[id] = true
		if !containsString(appIDs, id) {
			t.Errorf("retired app %s is not in the v1 allowlist", id)
		}
		if name := AppName(id); name != "" {
			t.Errorf("retired app %s has the display name %q, want none", id, name)
		}
	}
	for _, id := range appIDs {
		if retired[id] {
			continue
		}
		if strings.TrimSpace(AppName(id)) == "" {
			t.Errorf("allowlisted app %s has no display name", id)
		}
	}
	for id, name := range appNames {
		if !containsString(appIDs, id) {
			t.Errorf("display name %s = %q is not in the v1 allowlist", id, name)
		}
	}
	if AppName("org.example.Unknown") != "" {
		t.Error("an app off the list has a display name")
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestRetiredAppReportKeepsGenericPresentation runs the valid old Pilothouse
// record of the snosi fixture through the page's presentation and the v1
// report builder: the ID stays accepted and reportable, the title and hint
// name no retired product, and the raw app ID stays in the report.
func TestRetiredAppReportKeepsGenericPresentation(t *testing.T) {
	const id = "2b32f07ed829da93"
	it := itemByID(t, fixtureSystem(t).Items, id)
	if !it.KnownKind || it.Kind != KindAppProblem || !it.Reportable {
		t.Fatalf("old report %s: kind %q, known %v, reportable %v, want an accepted app problem",
			id, it.Kind, it.KnownKind, it.Reportable)
	}
	f, ok := it.Field("app_id")
	if !ok || !f.Valid || f.Value != "org.frostyard.pilothouse" {
		t.Fatalf("app_id field = %+v (found %v), want the valid v1 id", f, ok)
	}
	wantTitle := kindTitles[KindAppProblem]
	if got := Title(it); got != wantTitle {
		t.Errorf("title = %q, want the generic %q", got, wantTitle)
	}
	wantHint := kindHints[KindAppProblem] + " " + valueHints["app_problem.class=panic"]
	if got := Hint(it); got != wantHint {
		t.Errorf("hint = %q, want the generic %q", got, wantHint)
	}
	for _, text := range []string{Title(it), Hint(it)} {
		if strings.Contains(strings.ToLower(text), "pilothouse") {
			t.Errorf("presentation %q names the retired app", text)
		}
	}
	data, err := BuildPayload(it, "0b7f5c9e-3a1d-4c2b-8f6e-5d4c3b2a1908", "chairlift/0.14.0")
	if err != nil {
		t.Fatalf("BuildPayload() = %v, want a v1 report", err)
	}
	var doc payload
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if doc.Schema != SchemaID {
		t.Errorf("payload schema = %q, want %q", doc.Schema, SchemaID)
	}
	if doc.Detail["app_id"] != "org.frostyard.pilothouse" {
		t.Errorf("payload app_id = %v, want the raw v1 id", doc.Detail["app_id"])
	}
}

// retiredFrostreadID is the allowlisted v1 app ID of the retired Frostread.
const retiredFrostreadID = "org.frostyard.Frostread"

// TestRetiredFrostreadJournalKeepsGenericPresentation runs the real Frostread
// record of the user journal fixture through the page's presentation and the
// v1 report builder: the ID stays valid, accepted and reportable, the title
// and class hint name no retired product, and the raw app ID stays in the
// recorded values and in the report detail.
func TestRetiredFrostreadJournalKeepsGenericPresentation(t *testing.T) {
	items := AppItems(fixtureJournal(t), fixtureSystem(t).Envelope)
	var found bool
	var it Item
	for _, candidate := range items {
		if candidate.ValidString("app_id") == retiredFrostreadID {
			it, found = candidate, true
			break
		}
	}
	if !found {
		t.Fatalf("the journal fixture yields no item for %s", retiredFrostreadID)
	}
	if !it.KnownKind || it.Kind != KindAppProblem || !it.Reportable {
		t.Fatalf("old report: kind %q, known %v, reportable %v, want an accepted app problem",
			it.Kind, it.KnownKind, it.Reportable)
	}
	f, ok := it.Field("app_id")
	if !ok || !f.Valid || f.Value != retiredFrostreadID {
		t.Fatalf("app_id field = %+v (found %v), want the valid v1 id", f, ok)
	}
	if got := it.ValidString("class"); got != "panic" {
		t.Fatalf("class = %q, want the fixture's panic class", got)
	}
	wantTitle := kindTitles[KindAppProblem]
	if got := Title(it); got != wantTitle {
		t.Errorf("title = %q, want the generic %q", got, wantTitle)
	}
	wantHint := kindHints[KindAppProblem] + " " + valueHints["app_problem.class=panic"]
	if got := Hint(it); got != wantHint {
		t.Errorf("hint = %q, want the generic %q", got, wantHint)
	}
	for _, text := range []string{Title(it), Hint(it)} {
		if strings.Contains(strings.ToLower(text), "frostread") {
			t.Errorf("presentation %q names the retired app", text)
		}
	}
	data, err := BuildPayload(it, "0b7f5c9e-3a1d-4c2b-8f6e-5d4c3b2a1908", "chairlift/0.14.0")
	if err != nil {
		t.Fatalf("BuildPayload() = %v, want a v1 report", err)
	}
	var doc payload
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if doc.Schema != SchemaID {
		t.Errorf("payload schema = %q, want %q", doc.Schema, SchemaID)
	}
	if doc.Detail["app_id"] != retiredFrostreadID {
		t.Errorf("payload app_id = %v, want the raw v1 id", doc.Detail["app_id"])
	}
}

// A held_by_rollback outcome is a feature rollback, never an OS rollback.
func TestHeldByRollbackHintNamesAFeatureRollback(t *testing.T) {
	it := Item{Kind: KindSysextUpdateFailed, KnownKind: true, Fields: []Field{
		{Name: "outcome", Display: "held_by_rollback", Value: "held_by_rollback", Valid: true},
	}}
	got := Hint(it)
	if !strings.Contains(got, "feature rollback") {
		t.Errorf("hint = %q, want a feature rollback", got)
	}
	if strings.Contains(got, "the system rolled back") || strings.Contains(got, "updex") {
		t.Errorf("hint = %q blames the system or shows a command", got)
	}
}
