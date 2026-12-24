package i18n

// The msgids of the first run and the default apps offer. Every string the first-run window shows goes
// through T with one of these constants, and a string no catalog translates
// shows the English msgid. Changing a msgid drops its translations in every
// catalog. TestEveryEmbeddedMsgidIsAFirstRunMsgid fails when an embedded .po
// file holds a msgid that is not in Messages. The sentences are ChairLift's
// own: TestNoMsgidCopiesFirstSetup fails on one of First Setup's (ADR-0018).
const (
	// Header bar.
	MsgBack = "Back"
	MsgNext = "Next"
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
	MsgOfflineDesc         = "You can continue without a connection and install applications later from ChairLift"
	MsgCheckAgain          = "Check Again"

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
	MsgBrowsers         = "Browsers"
	MsgBrowsersDesc     = "Apps for browsing the web"
	MsgUtilities        = "Common Utilities"
	MsgUtilitiesDesc    = "Small tools for everyday tasks"
	MsgOffice           = "Office"
	MsgOfficeDesc       = "Documents, spreadsheets and slides"

	// Progress step.
	MsgProgress         = "Progress"
	MsgProgressDesc     = "This can take several minutes."
	MsgInstalling       = "Installing"
	MsgSettingUpFlathub = "Setting up Flathub"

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
	MsgStarterSkippedOffline = "This computer was offline, so the starter apps were not offered. You can find them later in Apps in ChairLift."
	MsgStarterIncomplete     = "Setup finished, but some starter apps were not installed"
	MsgStarterIncompleteNote = "The failed installs will not be retried automatically. See the error log, then find the starter apps later in Apps in ChairLift."

	// Reporting step (ADR-0015): the optional problem-reporting consent
	// of the first run, between Style and Apps.
	MsgReportingTitle      = "Problem Reports"
	MsgReportingDesc       = "ChairLift can send problem reports to frostyard so that problems get fixed. Nothing is sent until you turn this on, and you can change it at any time on the Problems page."
	MsgReportingSwitch     = "Send problem reports"
	MsgReportingOff        = "Off: nothing leaves this computer."
	MsgReportingOn         = "On: each report is shown before it is sent."
	MsgReportingOnAuto     = "On: reports are sent automatically, and ChairLift lists each one."
	MsgReportingWhat       = "What is sent"
	MsgReportingSaveFailed = "Could not save the problem reporting setting"

	// Apps page: missing core and starter apps.
	MsgNotInstalled              = "Not installed"
	MsgDefaultAppsOffer          = "Choose any of these default apps to install from Flathub."
	MsgCoreApps                  = "Core apps"
	MsgCoreAppsScope             = "Install for everyone on this computer."
	MsgStarterApps               = "Starter apps"
	MsgStarterAppsScope          = "Install for your account only."
	MsgInstallDefaultSelection   = "Install selected apps"
	MsgConfirmDefaultInstall     = "Install the selected apps?"
	MsgDefaultInstallScope       = "Core apps install for everyone on this computer. Starter apps install for your account only. ChairLift adds Flathub for your account if needed."
	MsgDefaultDryRun             = "[DRY-RUN] Preview: no apps were installed"
	MsgInstallingDefaultApps     = "Installing selected apps"
	MsgCheckingDefaultConnection = "Checking the connection to Flathub…"
	MsgWaitingDefaultInstall     = "Waiting for other tasks to finish…"
	MsgPreparingDefaultInstall   = "Preparing to install…"
	MsgCheckingDefaultApps       = "Checking installed apps…"
	MsgDefaultInventoryFailed    = "Could not check which default apps are installed."
	MsgCheckDefaultAppsAgain     = "Check installed apps again"
	MsgDefaultAppsOffline        = "Could not reach Flathub. Check your internet connection and try again."
	MsgTryDefaultInstallAgain    = "Try again"
	MsgDefaultInstallProblem     = "Could not finish setting up the installation. Try again later."
	MsgDefaultAppFailed          = "Could not install {}. Try again later."
)

// Messages lists every translatable msgid.
var Messages = []string{
	MsgBack, MsgNext, MsgClose,
	MsgHello, MsgWelcomeDesc, MsgStart, MsgAccessibility,
	MsgCheckingConnection, MsgCheckingDesc, MsgOpenSettings, MsgNoInternet,
	MsgConnectionAvailable, MsgConnectionDesc, MsgOfflineDesc, MsgCheckAgain,
	MsgColorScheme, MsgColorSchemeDesc, MsgLight, MsgLightMode, MsgDark, MsgDarkMode,
	MsgApplications, MsgApplicationsDesc, MsgSelectApps,
	MsgBrowsers, MsgBrowsersDesc, MsgUtilities, MsgUtilitiesDesc, MsgOffice, MsgOfficeDesc,
	MsgProgress, MsgProgressDesc, MsgInstalling, MsgSettingUpFlathub,
	MsgFinished, MsgFinishedDesc, MsgExit, MsgSetupFailed, MsgErrorLog, MsgDryRunFinished,
	MsgCompletionFailed, MsgCompletionFailedDesc, MsgFinishedWithErrors,
	MsgStarterSkippedOffline, MsgStarterIncomplete, MsgStarterIncompleteNote,
	MsgReportingTitle, MsgReportingDesc, MsgReportingSwitch, MsgReportingOff,
	MsgReportingOn, MsgReportingOnAuto, MsgReportingWhat, MsgReportingSaveFailed,
	MsgNotInstalled,
	MsgDefaultAppsOffer,
	MsgCoreApps,
	MsgCoreAppsScope,
	MsgStarterApps,
	MsgStarterAppsScope,
	MsgInstallDefaultSelection,
	MsgConfirmDefaultInstall,
	MsgDefaultInstallScope,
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
}
