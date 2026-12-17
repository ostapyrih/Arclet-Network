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

Plain build uploads still work. For a build whose achievement set should
be published, generate a declaration from the unmodified game.json used to
build the *exact final* .arc before its first upload:

    python3 tools/achievement-declarations.py game.json game.arc game.achievements.json
    arclet upload game.arc --achievement-declarations game.achievements.json

The generator lives outside the pinned SDK payload. It attaches a versioned
game ID, version, SHA-512 digest, and normalized declarations. The owner
uploads it together with the package; the API verifies the hash/version/ID
and freezes it with the build and every build review. If a binary was
uploaded without declarations, the exact old digest stays unchanged: make
a new build/version instead of retrofitting a declaration. A declaration is
the owner's attestation, not proof that the game follows those rules.

Only the project owner can publish presentation, and not in Development.
The feature checks both the exact reviewed hash/version in the signed Store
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
