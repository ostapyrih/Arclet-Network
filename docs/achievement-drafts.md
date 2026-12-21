# Achievement presentation drafts

In Developer Console → Services → Achievements, a project owner can draft
English/Ukrainian display text, a square icon and secret visibility. Source
IDs come from the synced SDK draft. Review both preview states before saving;
preview buttons simulate a player card and cannot award progress. Nothing in
these drafts is publicly visible. An imported declaration disappearing from
the SDK marks its existing draft as detached rather than deleting it.

The achievement ID is a lowercase code with up to 24 ASCII characters (first
character a letter, remaining letters, digits or underscores). The binary
calls the award API and reports progress. Web drafts are kept separately from
game.json, the release package, device sync, account progress and profile
visibility baselines. Do not reuse a released ID for a different requirement.

## Release-bound publishing

The declarations are part of the sources: Network reads them from `game.json` in the
uploaded `.arcb` and freezes them with the release and every review. Changing them needs
a new version. A declaration is the owner's attestation, not proof that the game follows
those rules.

Only the project owner can publish presentation, and not in Development.
The feature checks both the exact reviewed source digest and version in the signed Store
catalog and fresh revisions for all matching web drafts. SDK-only drafts,
legacy reports and unreviewed binaries do not authorize any public metadata.
The current release's verified declarations define the completion denominator.
Locked secrets omit title, description, code, icon and progress from the
browser response; an icon URL is accessible only if its award is nonsecret or
earned on the viewer's visible profile. Existing .ach files, console
labels, unlock rules and sync wire responses are not changed. The profile
keeps previously earned awards separately when they are not in the current
release, respecting the existing personal history baseline. Legacy releases
without verified declarations continue to show observed unlock counts.

If an existing ID's goal changes, presentation publication is rejected. Use
a new ID and a new build, and consider the old ID historically earned.
