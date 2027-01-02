; GHMS-Setup.exe: one file that puts the hotel system on a hotel's Windows PC
; (T240). README "A hotel's own Windows computer" explains the choices.
;
; Built by deploy/windows/build-setup.ps1, never by hand:
;   ISCC /DHmsExe=...\hms.exe /DWinSW=...\WinSW-x64.exe /DBuild=12 GHMS.iss
;
; Inno Setup is a build tool only. Everything the hotel needs is inside the
; file; while installing, the only address used is the platform's.

#ifndef HmsExe
  #error Give /DHmsExe=path of the hms.exe that was signed for updates
#endif
#ifndef WinSW
  #error Give /DWinSW=path of the checked WinSW-x64.exe
#endif
#ifndef Build
  #define Build "0"
#endif
#ifndef Version
  #define Version "1.0." + Build
#endif
#ifndef Cloud
  #define Cloud "https://ghms.ng"
#endif
#define Service "hms-hotel"

[Setup]
AppId={{6C0E6E53-7B0B-4F2B-9A57-6E1B6B8E2A40}
AppName=GHMS hotel system
AppVersion={#Version}
AppVerName=GHMS hotel system {#Version}
AppPublisher=ghms.ng
AppPublisherURL=https://ghms.ng
AppSupportURL=https://ghms.ng/help/hotel-computer
VersionInfoVersion={#Version}.0
VersionInfoCompany=ghms.ng
VersionInfoProductName=GHMS hotel system
VersionInfoDescription=GHMS hotel system setup
OutputBaseFilename=GHMS-Setup
OutputDir=out
SetupIconFile=ghms.ico
UninstallDisplayIcon={app}\ghms.ico
UninstallDisplayName=GHMS hotel system
; The look is ours and the same on Windows 10 and 11 (T253). The pictures are
; drawn by art\draw.py; Setup takes the one that fits the screen.
WizardStyle=modern windows11 hidebevels
WizardBackColor=white
WizardImageFile=art\side-*.png
WizardSmallImageFile=art\top-*.png
WizardImageBackColor=white
WizardSmallImageBackColor=white
; 64-bit Windows 10 and 11 only.
MinVersion=10.0.10240
ArchitecturesAllowed=x64os
ArchitecturesInstallIn64BitMode=x64os
PrivilegesRequired=admin
; The program is where only administrators can change it. The hotel's records
; are in ProgramData, or stay where an older installation has them.
DefaultDirName={autopf64}\GHMS
DisableDirPage=yes
UsePreviousAppDir=no
DisableProgramGroupPage=yes
DefaultGroupName=GHMS
DisableWelcomePage=no
DisableReadyPage=yes
AllowCancelDuringInstall=no
CloseApplications=no
RestartIfNeededByRun=no
SetupMutex=GHMS-Setup
SetupLogging=yes
Compression=lzma2/ultra64
SolidCompression=yes

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"

#ifdef Scale
[LangOptions]
; Only for tests: as large as on a screen at 150 or 200%.
DialogFontSize={#Scale}
WelcomeFontSize={#Int(Scale) * 3 / 2}
#endif

[Messages]
SetupWindowTitle=GHMS setup
WelcomeLabel1=Welcome to GHMS
ButtonInstall=&Install
WizardPreparing=Getting ready
PreparingDesc=If this hotel has records on this computer, a copy of them is made first.
WizardInstalling=Setting up your hotel
InstallingLabel=This takes a minute or two. Leave the computer on.
StatusExtractFiles=Copying the program ...
StatusCreateIcons=Putting your hotel on the desktop ...
StatusSavingUninstall=Finishing ...
FinishedHeadingLabel=Your hotel system is ready
ClickFinish=
OnlyOnTheseArchitectures=This computer has a 32-bit or ARM version of Windows. GHMS needs 64-bit Windows 10 or 11.%n%nNothing on this computer was changed.
WinVersionTooLowError=This computer's Windows is too old. GHMS needs 64-bit Windows 10 or 11.%n%nNothing on this computer was changed.
AdminPrivilegesRequired=You need to be an administrator of this computer to install GHMS. Sign in as one and open the file again.
ConfirmUninstall=Remove the GHMS hotel system from this computer?
SetupAppRunningError=GHMS setup is already open. Finish or close that one first.

[Files]
Source: "{#HmsExe}"; DestDir: "{app}"; DestName: "hms.exe"; Flags: ignoreversion
Source: "{#WinSW}"; DestDir: "{app}"; DestName: "hms-service.exe"; Flags: ignoreversion
Source: "ghms.ico"; DestDir: "{app}"; Flags: ignoreversion; AfterInstall: MakeIcon
Source: "licences\WinSW.txt"; DestDir: "{app}\licences"; Flags: ignoreversion

[Icons]
; Called what the hotel is called, with its initials as the picture.
Name: "{group}\{code:HotelLabel}"; Filename: "{app}\Open hotel system.url"; IconFilename: "{app}\{code:HotelIcon}"; Comment: "Front desk, bookings and bills"
Name: "{commondesktop}\{code:HotelLabel}"; Filename: "{app}\Open hotel system.url"; IconFilename: "{app}\{code:HotelIcon}"; Comment: "Front desk, bookings and bills"

[Run]
Filename: "{code:StaffHere}"; Description: "Open the hotel system now"; Flags: postinstall shellexec nowait skipifsilent; Check: Worked

[UninstallDelete]
Type: files; Name: "{app}\Open hotel system.url"
Type: files; Name: "{app}\hms-service.xml"
Type: files; Name: "{app}\hotel*.ico"
Type: files; Name: "{app}\hms-service.*.log"
Type: dirifempty; Name: "{app}"

[Code]
#include "GHMS.pas"
