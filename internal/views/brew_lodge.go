package views

import (
	"fmt"
	"os/exec"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/frostyard/chairlift/internal/homebrew"
	"github.com/frostyard/chairlift/internal/shellsetup"
	"github.com/frostyard/chairlift/internal/views/actionmsg"
	"github.com/frostyard/chairlift/internal/views/actionstate"
	"github.com/frostyard/chairlift/internal/views/pageview"
	"github.com/frostyard/frostui"
)

const (
	lodgeCask   = "frostyard/tap/lodge"
	lodgeAppID  = "org.frostyard.Lodge.desktop"
	lodgeAction = "Install Lodge"
	miseInstall = "curl -fsSL https://mise.run | sh"
)

type lodgeOffer struct {
	action    brewAction
	installed bool
	status    lodgeStatus
	refresh   actionstate.RefreshGate
}

type lodgeStatus struct {
	setup, app, mise bool
}

func (be brewBackend) readLodgeStatus(setup shellsetup.Setup) lodgeStatus {
	var status lodgeStatus
	if be.lookupApp != nil {
		found, err := be.lookupApp(lodgeAppID)
		status.app = found && err == nil
	}
	var home string
	if be.home != nil {
		home, _ = be.home()
	}
	status.mise = miseAvailable(home)
	status.setup = setup.HasLodgeSetup()
	return status
}

func miseAvailable(home string) bool {
	if _, err := exec.LookPath("mise"); err == nil {
		return true
	}
	if !filepath.IsAbs(home) {
		return false
	}
	_, err := exec.LookPath(filepath.Join(home, ".local", "bin", "mise"))
	return err == nil
}

// Refresh the card's local probes independently of Homebrew's inventory.
// The marker can change while the window is away even if brew is slow.
func (b *Brew) refreshLodgeStatus() {
	lodge := &b.bundles.lodge
	be, setup := b.be, b.bundles.shell.backend
	gen := lodge.refresh.Begin()
	Go(b.env, func() lodgeStatus { return be.readLodgeStatus(setup) }, func(status lodgeStatus) {
		if lodge.refresh.IsCurrent(gen) {
			lodge.status = status
		}
	})
}

func (b *Brew) lodgeOffered() bool {
	return b.BundlesAvailable() && b.bundles.homebrew
}

func (b *Brew) askLodge(target appActionTarget) {
	lodge := &b.bundles.lodge
	if !b.lodgeOffered() || lodge.installed || !lodge.action.take() {
		return
	}
	b.env.askAppAction(target, frostui.Confirm{
		Title:    "Install Lodge?",
		Body:     "Homebrew will trust and install the Lodge package from Frostyard. Installing does not set up Lodge.",
		Action:   "Install",
		Details:  []frostui.KeyValue{{Key: "Command", Value: pageview.BrewInstallCommand(lodgeCask, true), Mono: true}},
		OnCancel: lodge.action.restore,
		OnConfirm: func() {
			if lodge.installed {
				lodge.action.restore()
				return
			}
			b.runLodgeInstall(lodge)
		},
	})
}

func (b *Brew) runLodgeInstall(lodge *lodgeOffer) {
	lodge.action.running = "Installing…"
	install := b.be.install
	dry := b.env.DryRun || b.dryRun()
	b.enqueue(brewKey(homebrew.Cask, lodgeCask), "Installing Lodge", true, func() error { return install(lodgeCask, true) }, func(err error) {
		lodge.action.restore()
		if brewCanceled(err) {
			return
		}
		if err != nil {
			b.env.ToastError(fmt.Sprintf("Install failed: %v", err))
			return
		}
		b.notify(dry, actionmsg.Install(dry, "Lodge"))
		if !dry {
			lodge.installed = true
			b.env.Record(brewJobSource, "Installed Lodge", "cask")
			b.refreshBundleInventory()
			b.RefreshApps()
		}
	})
}

func (b *Brew) drawLodge() {
	lodge := &b.bundles.lodge
	frostui.Card().Key("offer:lodge").Style(s.Padding(frostui.SpaceS, frostui.SpaceM)).Children(func() {
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center), s.Wrap(true)).Children(func() {
			frostui.IconTile("system-software-install", frostui.Accent, 32)
			ui.Column().Style(s.Grow(1), s.Gap(frostui.SpaceXS)).Children(func() {
				frostui.Strong("Lodge")
				frostui.Caption("Keep your Bash, Git and tool settings together.").Style(s.Wrap(true))
				if !lodge.installed {
					frostui.Caption("Installs the Lodge command and chezmoi.").Style(s.Wrap(true))
				} else {
					guidance := "To set up Lodge, run lodge setup in Terminal."
					switch {
					case lodge.status.setup:
						guidance = "Lodge is set up."
					case lodge.status.app:
						guidance = "To set up Lodge, open the Lodge app."
					}
					frostui.Caption(guidance).Style(s.Wrap(true))
				}
			})
			if lodge.installed {
				frostui.IconPill("object-select", "Installed", frostui.Success)
				if lodge.status.app {
					frostui.LabeledButton("go-next", "Open Lodge", false).OnClick(func() {
						b.env.launchNamedApp(b.env.LaunchDesktopApp, lodgeAppID, "Lodge")
					})
				}
				return
			}
			busy := lodge.action.running != ""
			var btn ui.Element
			if busy {
				btn = ui.Button(lodge.action.running)
			} else {
				btn = frostui.PrimaryButton(lodgeAction)
			}
			target := appActionTarget{tab: appsTabBundles, key: "offer:lodge"}
			BusyButton(btn.Label(lodgeAction), func() bool { return busy }, func() {
				b.askLodge(target)
				b.env.Changed()
			})
			b.env.restoreAppActionFocus(btn, target)
		})
		if lodge.installed && !lodge.status.mise {
			drawMiseStep()
		}
	})
}

func drawMiseStep() {
	ctx := ui.Current()
	ui.Column().Style(s.Gap(frostui.SpaceXS), s.Padding(frostui.SpaceS, 0, 0, 0)).Children(func() {
		frostui.Caption("Lodge uses mise to install language tools. To install mise, run this in a terminal:").Style(s.Wrap(true))
		ui.Row().Style(s.Gap(frostui.SpaceM), s.Align(s.Center), s.Wrap(true)).Children(func() {
			frostui.Mono(miseInstall).Style(s.Wrap(true))
			frostui.LabeledButton("edit-copy", "Copy command", false).OnClick(func() { ctx.WriteClipboard(miseInstall) })
		})
		frostui.Caption("(it installs ~/.local/bin/mise).").Style(s.Wrap(true))
	})
}
