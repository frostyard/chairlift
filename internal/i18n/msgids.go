package i18n

import "github.com/frostyard/chairlift/internal/launchmode"

// The msgids of the first run and the default apps offer. Every string the first-run window shows goes
// through T with one of these constants, and a string no catalog translates
// shows the English msgid. Changing a msgid drops its translations in every
// catalog. TestEveryEmbeddedMsgidIsAFirstRunMsgid fails when an embedded .po
// file holds a msgid that is not in Messages. The sentences are ChairLift's
// own: TestNoMsgidCopiesFirstSetup fails on one of First Setup's (ADR-0018).
const (
	// Window title and header bar.
	MsgWelcomeTitle = "Welcome"
	MsgBack         = "Back"
	MsgNext         = "Next"
	// Toasts: the name of the button that closes a toast.
	MsgClose = "Close"

	// Welcome step. MsgHello carries one "{}" placeholder for the
	// user's name; use Format.
	MsgHello         = "Welcome, {}"
	MsgWelcomeDesc   = "A few short steps get this computer ready."
	MsgStart         = "Start"
	MsgAccessibility = "Accessibility"

	// Connectivity step.
	MsgCheckingConnection  = "Checking Connection"
	MsgCheckingDesc        = "This takes a few seconds."
	MsgOpenSettings        = "Open Settings"
	MsgNoInternet          = "You are offline"
	MsgConnectionAvailable = "Connection available"
	MsgConnectionDesc      = "This computer can reach the internet."
	MsgOfflineDesc         = "You can continue without a connection and install applications later from " +
		launchmode.DisplayName
	MsgCheckAgain = "Check Again"

	// Style step.
	MsgColorScheme     = "Color Scheme"
	MsgColorSchemeDesc = "Pick a light or dark look for the desktop."
	MsgLight           = "Light"
	MsgLightMode       = "Light Mode"
	MsgDark            = "Dark"
	MsgDarkMode        = "Dark Mode"

	// Apps step.
	MsgApplications     = "Applications"
	MsgApplicationsDesc = "Install a starter set from Flathub."
	MsgSelectApps       = "Use the switches to keep only what you want."
	MsgOneAppSelected   = "1 app selected"
	MsgAppsSelected     = "{} apps selected"
	MsgInstall          = "Install"
	MsgAlreadyInstalled = "Already installed"
	MsgBrowsers         = "Browsers"
	MsgBrowsersDesc     = "Apps for browsing the web"
	MsgUtilities        = "Common Utilities"
	MsgUtilitiesDesc    = "Small tools for everyday tasks"
	MsgOffice           = "Office"
	MsgOfficeDesc       = "Documents, spreadsheets and slides"

	// Progress step.
	MsgProgress          = "Progress"
	MsgProgressDesc      = "This can take several minutes."
	MsgInstalling        = "Installing"
	MsgSettingUpFlathub  = "Setting up Flathub"
	MsgInstallFailed     = "Could not install {}."
	MsgSetupCloseRefused = "You can close this window once setup finishes, including any app installs."

	// Done step.
	MsgFinished     = "Finished!"
	MsgFinishedDesc = "This computer is ready."
	MsgExit         = "Exit"
	MsgSetupFailed  = "Setup failed: "
	MsgErrorLog     = "Error log"
	// Done step: the dry-run description (ADR-0009 preview wording).
	MsgDryRunFinished = "[DRY-RUN] Preview: first run finished — no changes made"
	// Done step: the completion could not be recorded.
	MsgCompletionFailed     = "Could not record that the first run is finished"
	MsgCompletionFailedDesc = "The first run starts again at your next login"
	// Done step: the completion failed, and the next login does not
	// start the first run again (a marker exists) or that is unknown (no
	// config home).
	MsgFinishedWithErrors = "Setup finished with errors"

	// Done step: starter apps. Skipped offline; installation incomplete.
	// Neither promises a retry; both name where starter apps are later.
	MsgStarterSkippedOffline = "This computer was offline, so the starter apps were not offered. " +
		"You can find them later in Apps in " + launchmode.DisplayName + "."
	MsgStarterIncomplete     = "Setup finished, but some starter apps were not installed"
	MsgStarterIncompleteNote = "The failed installs will not be retried automatically. " +
		"See the error log, then find the starter apps later in Apps in " + launchmode.DisplayName + "."

	// Reporting step (ADR-0015): the optional problem-reporting consent
	// of the first run, between Style and Apps.
	MsgReportingTitle = "Problem Reports"
	MsgReportingDesc  = launchmode.DisplayName + " can send problem reports to frostyard so that problems get fixed. " +
		"Nothing is sent until you turn this on, and you can change it at any time on the Problems page."
	MsgReportingSwitch     = "Send problem reports"
	MsgReportingPreview    = "Preview only. Reporting choices are not saved."
	MsgReportingOff        = "Off: nothing leaves this computer."
	MsgReportingOn         = "On: each report is shown before it is sent."
	MsgReportingOnAuto     = "On: reports are sent automatically, and " + launchmode.DisplayName + " lists each one."
	MsgReportingSaveFailed = "Could not save the problem reporting setting"

	// The same privacy summary is shown in Welcome and on the Problems page.
	MsgReportingWhat         = "What is sent"
	MsgReportingReportFields = "A report includes the week, the system and " + launchmode.DisplayName + " versions, and a random report ID. " +
		"A problem report adds the kind of problem and limited details, like an error code."
	MsgReportingCountFields = "The weekly count shows roughly how long ago the system was installed and records the update channel as latest or other. " +
		"It has no problem details."
	MsgReportingExcluded    = "Reports never include your account name, computer name, machine ID, log text, error messages, crash dumps, or the names or contents of your files."
	MsgReportingPrivacyPage = "Read the full privacy notice online"

	// Apps page: missing core and starter apps.
	MsgNotInstalled            = "Not installed"
	MsgDefaultAppsOffer        = "Choose any of these default apps to install from Flathub."
	MsgCoreApps                = "Core apps"
	MsgCoreAppsScope           = "Install for everyone if allowed, or for your account if available."
	MsgStarterApps             = "Starter apps"
	MsgStarterAppsScope        = "Install for your account only."
	MsgInstallDefaultSelection = "Install selected apps"
	MsgConfirmDefaultInstall   = "Install the selected apps?"
	MsgDefaultInstallScope     = launchmode.DisplayName + " installs these apps from Flathub."
	MsgDefaultInstallAdmin     = "An administrator has to install core apps for everyone."
	MsgDefaultInstallFallback  = "If you cannot install core apps for everyone, " +
		launchmode.DisplayName + " installs them for your account only."
	MsgDefaultForEveryoneIfAllowed = "For everyone if allowed"
	MsgInstalledForYouOnly         = "Installed for you only"
	MsgDefaultInstallUserRemote    = launchmode.DisplayName + " adds Flathub for your account if needed."
	MsgDefaultDryRun               = "[DRY-RUN] Preview: no apps were installed"
	MsgInstallingDefaultApps       = "Installing selected apps"
	MsgCheckingDefaultConnection   = "Checking the connection to Flathub…"
	MsgWaitingDefaultInstall       = "Waiting for other tasks to finish…"
	MsgPreparingDefaultInstall     = "Preparing to install…"
	MsgCheckingDefaultApps         = "Checking installed apps…"
	MsgDefaultInventoryFailed      = "Could not check which default apps are installed."
	MsgCheckDefaultAppsAgain       = "Check installed apps again"
	MsgDefaultAppsOffline          = "Could not reach Flathub. Check your internet connection and try again."
	MsgTryDefaultInstallAgain      = "Try again"
	MsgDefaultInstallProblem       = "No apps were installed. {}. Check the installed apps and try again."
	MsgDefaultAppFailed            = "Could not install {}: {}"
	MsgDefaultTryLater             = "Try again later."
	MsgDefaultForEveryone          = "For everyone"
	MsgDefaultForYou               = "For you only"
	MsgDefaultRefreshBeforeInstall = launchmode.DisplayName + " is checking installed apps. When it finishes, confirm your selection again."
	MsgDefaultOfferChanged         = "The offer has changed. Check which apps are still available to install."
	MsgDefaultSystemCheckFailed    = "Could not check the system installation"
	MsgDefaultUserCheckFailed      = "Could not check your installation"
	MsgDefaultUserFlathubFailed    = "Flathub could not be set up for your account."
	MsgDefaultFlathubSetupFailed   = "Could not set up Flathub for your account: {}"
	MsgDefaultAppInstalled         = "Installed {}"
	MsgDefaultAppsInstalled        = "Installed {} apps"
	MsgDefaultAlreadyInstalled     = "The selected apps are already installed."
	MsgDefaultInstallIncomplete    = "Some apps could not be installed. Review the offer and try again."
)

// Messages lists every translatable msgid.
var Messages = []string{
	MsgWelcomeTitle, MsgBack, MsgNext, MsgClose,
	MsgHello, MsgWelcomeDesc, MsgStart, MsgAccessibility,
	MsgCheckingConnection, MsgCheckingDesc, MsgOpenSettings, MsgNoInternet,
	MsgConnectionAvailable, MsgConnectionDesc, MsgOfflineDesc, MsgCheckAgain,
	MsgColorScheme, MsgColorSchemeDesc, MsgLight, MsgLightMode, MsgDark, MsgDarkMode,
	MsgApplications, MsgApplicationsDesc, MsgSelectApps, MsgOneAppSelected, MsgAppsSelected, MsgInstall, MsgAlreadyInstalled,
	MsgBrowsers, MsgBrowsersDesc, MsgUtilities, MsgUtilitiesDesc, MsgOffice, MsgOfficeDesc,
	MsgProgress, MsgProgressDesc, MsgInstalling, MsgSettingUpFlathub, MsgInstallFailed, MsgSetupCloseRefused,
	MsgFinished, MsgFinishedDesc, MsgExit, MsgSetupFailed, MsgErrorLog, MsgDryRunFinished,
	MsgCompletionFailed, MsgCompletionFailedDesc, MsgFinishedWithErrors,
	MsgStarterSkippedOffline, MsgStarterIncomplete, MsgStarterIncompleteNote,
	MsgReportingTitle, MsgReportingDesc, MsgReportingSwitch, MsgReportingPreview, MsgReportingOff,
	MsgReportingOn, MsgReportingOnAuto, MsgReportingSaveFailed,
	MsgReportingWhat, MsgReportingReportFields, MsgReportingCountFields, MsgReportingExcluded, MsgReportingPrivacyPage,
	MsgNotInstalled,
	MsgDefaultAppsOffer,
	MsgCoreApps,
	MsgCoreAppsScope,
	MsgStarterApps,
	MsgStarterAppsScope,
	MsgInstallDefaultSelection,
	MsgConfirmDefaultInstall,
	MsgDefaultInstallScope,
	MsgDefaultInstallAdmin,
	MsgDefaultInstallFallback,
	MsgDefaultForEveryoneIfAllowed,
	MsgInstalledForYouOnly,
	MsgDefaultInstallUserRemote,
	MsgDefaultDryRun,
	MsgInstallingDefaultApps,
	MsgCheckingDefaultConnection,
	MsgWaitingDefaultInstall,
	MsgPreparingDefaultInstall,
	MsgCheckingDefaultApps,
	MsgDefaultInventoryFailed,
	MsgCheckDefaultAppsAgain,
	MsgDefaultAppsOffline,
	MsgTryDefaultInstallAgain,
	MsgDefaultInstallProblem,
	MsgDefaultAppFailed,
	MsgDefaultTryLater,
	MsgDefaultForEveryone,
	MsgDefaultForYou,
	MsgDefaultRefreshBeforeInstall,
	MsgDefaultOfferChanged,
	MsgDefaultSystemCheckFailed,
	MsgDefaultUserCheckFailed,
	MsgDefaultUserFlathubFailed,
	MsgDefaultFlathubSetupFailed,
	MsgDefaultAppInstalled,
	MsgDefaultAppsInstalled,
	MsgDefaultAlreadyInstalled,
	MsgDefaultInstallIncomplete,
}
