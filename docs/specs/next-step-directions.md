# Spec: Next-step directions in Snow Manager

These directions name the control to use when Fonts or the phone link
needs setup elsewhere, or when the system image has not been checked.

| Where | Condition | Destination |
| --- | --- | --- |
| Apps → Bundles → Fonts | The shell setup line is the missing prerequisite for the prompt icons | **Set it up** on **Shell workflow** |
| Apps → Bundles → Fonts | The shell setup line is the missing prerequisite for the ls icons | **Set it up** on **Everyday terminal** |
| Features → Connect your phone | GNOME user extensions are off | **Use Extensions** in **Extension Manager** |
| Overview | The system image source is available and unchecked, no Go back is known to be queued, and Updates is visible | **Open System image in Updates** opens the **System image** card on **Updates** |

- If the named terminal bundle has no row and a legacy **cli** row provides
  its setup, the Fonts direction names **cli** instead.
- The Fonts and phone directions are text. The Overview link does not start
  a check or download. **Check and download** is a separate action.

## References

- [Font setup rationale](../adr/0033-keep-bundle-font-setup-separate-from-shell-files.md)
- [Fonts bundle setup](../design/package-managers.md#fonts-bundle-setup)
- [Connect your phone](../design/overview.md#connect-your-phone)
