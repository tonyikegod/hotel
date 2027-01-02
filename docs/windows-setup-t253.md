# The Windows setup file, redesigned (T253)

2 January 2027. Tried on GitHub's Windows machine (Windows Server 2025, x64: the
same base as Windows 11 24H2) by `tools/setupcheck/setupcheck.py`.

## What changed for a hotel

| | Before | Now |
|---|---|---|
| The icon on the desktop | "Open hotel system", the GHMS mark | The hotel's own name, with its initials |
| Before anything is changed | Disk space; the port without a word | Windows, disk, memory, internet and clock, port and the records from end to end, each in a plain sentence, with what to do and **Check again** |
| Pages to answer | 3 | 2; "Replacing a computer" is a tick under the code |
| While it installs | Names of files | A percentage and four steps that are ticked off |
| The last page | An address to type on phones | The same, and a code to point a phone at |
| The firewall | Opened without asking | Asked (`/PHONES=0` leaves it alone), and remembered |
| An update | The same words as a first installation | The hotel's name, and "is up to date" |

The staff's and owner's sign-in comes alive once (about 4 seconds), then nothing
moves. Whoever asked Windows or the phone for less motion gets a still picture.

Nothing was changed in how records are copied first, how an update that doesn't
start is undone, how updates are signed, or what removing leaves.

## Measured

| | 1 January, before | 2 January, now |
|---|---|---|
| The setup file | 18.1 MB | 18.8 MB |
| A first installation, until the staff app answers | 11 s | 11 s |
| An update, with the copy of the records | 7 s | 7 s |

It is not smaller or faster: a stronger compression setting made no difference
worth having, as nearly all of it is the program itself. The sign-in picture is
9 KB (2 KB packed). One run each, on a fast machine: a hotel's PC takes longer.

## Found and put right on the way

- Setup lost the letters of Nigeria's languages: "Ọlá's Inn" had no icon at all.
- After a change of name, Windows went on showing the old initials.
- A hotel named like another program on the PC would have taken its icon's place.

## What stops a release to hotels

1. **There is no release yet.** The Downloads page and the dashboard have
   nothing to offer until the owner makes the first signed release.
2. **The file is not signed for Windows.** Without a code signing certificate in
   the owner's name, Windows warns everybody who opens it ("Windows protected
   your PC"). The build signs it as soon as `WINDOWS_CERTIFICATE` and
   `WINDOWS_CERTIFICATE_PASSWORD` are set. Nobody else can buy or hold that.
3. **Nobody has tried it on a real hotel PC.** Windows 10 and 11 Home and Pro,
   antivirus programs, a power cut and a restart, and a real screen at 125 to
   200% are in [pilot-checklist.md](pilot-checklist.md). Here, larger screens
   were imitated with larger letters.

ARM64 is refused with a message, as before: nothing was tried there.
