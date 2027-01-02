{ The thinking part of GHMS-Setup.exe (GHMS.iss). The hotel's records are
  never touched here except to copy them: what they hold is asked of hms.exe
  ("hms setup look"), and connecting is "hms edge -setup-only". }

const
  Key = 'Software\GHMS';
  Service = '{#Service}';
  { Where Windows keeps the entry under Apps: AppId in GHMS.iss. }
  Listed = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{6C0E6E53-7B0B-4F2B-9A57-6E1B6B8E2A40}_is1';
  MB = 1048576;
  { What the desktop icon was called before it had the hotel's name (T253). }
  FirstLabel = 'Open hotel system';
  { Colours, written blue, green, red. }
  Night = $5A2712;
  Green = $3D8015;
  Amber = $0953B4;
  Red = $1C1CB9;
  Grey = $6B5D50;

var
  { what was found on this computer }
  DataDir: String;       { the hotel's records }
  OldDir: String;        { where the program is now, '' = not installed }
  OldPort: Integer;
  OldEnv: String;        { settings an operator added to the old service }
  OldVersion: String;
  Found, Linked, Restoring, ShiftOpen: Boolean;
  Staff: Integer;
  HotelName: String;
  FoundBuild: Int64;     { the newest build that has run here }

  { what setup did }
  Connected, Stopped, Finished, RolledBack: Boolean;
  Port, WifiAt, PhonesAt: Integer;
  Busy, Address, AdminName, SafeCopy, Trouble, WifiNames: String;

  Shortcut: String;      { what the icon on the desktop is called }
  IconFile: String;      { and the file with its picture }

  { the pages }
  Pc: TInputOptionWizardPage;
  Marks, Says: array of TNewStaticText;   { the system check, line by line }
  Advice, StepNote, Percent, DashLink, QrSays: TNewStaticText;
  Again: TNewButton;
  Bar: TNewProgressBar;
  DoneMarks, DoneSays: array of TNewStaticText;
  ShowPw, Replace: TNewCheckBox;
  Qr: TBitmapImage;
  Code: TInputQueryWizardPage;
  Working: TOutputMarqueeProgressWizardPage;

function SetEnvironmentVariable(Name, Value: String): Boolean;
  external 'SetEnvironmentVariableW@kernel32.dll stdcall';

{ ---- small tools ---- }

procedure Say(S: String);
begin
  Log('GHMS: ' + S);
end;

function Num(B: Boolean): String;
begin
  if B then Result := '1' else Result := '0';
end;

function Root: String;
begin
  Result := ExpandConstant('{commonappdata}\GHMS');
end;

function Hms: String;
begin
  Result := ExpandConstant('{tmp}\hms.exe');
end;

{ Tool runs one of Windows' own programs, out of sight. }
function Tool(Name, Params: String): Integer;
begin
  if not Exec(ExpandConstant('{sys}\') + Name, Params, '', SW_HIDE, ewWaitUntilTerminated, Result) then
    Result := -1;
  Say(Name + ' ' + Params + ' = ' + IntToStr(Result));
end;

function Ask(Exe, Params: String; var Lines: TArrayOfString; var Errors: String): Integer;
var
  Got: TExecOutput;
  I: Integer;
begin
  Errors := '';
  SetArrayLength(Lines, 0);
  try
    if not ExecAndCaptureOutput(Exe, Params, '', SW_HIDE, ewWaitUntilTerminated, Result, Got) then
      Result := -1;
    Lines := Got.StdOut;
    for I := 0 to GetArrayLength(Got.StdErr) - 1 do
      Errors := Errors + Got.StdErr[I] + #13#10;
  except
    Result := -1;
    Errors := GetExceptionMessage;
  end;
end;

{ Value reads "name=value" from an answer of hms.exe. }
function Value(Lines: TArrayOfString; Name: String): String;
var
  I: Integer;
begin
  Result := '';
  for I := 0 to GetArrayLength(Lines) - 1 do
    if Pos(Name + '=', Lines[I]) = 1 then
      Result := Trim(Copy(Lines[I], Length(Name) + 2, 1000));
end;

{ Letters turns \xe1\xbb\x8c back into the letter: hms.exe sends names like
  that, because what Windows passes between programs loses some of them. }
function Letters(S: String): String;
var
  P: Integer;
  Bytes: AnsiString;
begin
  Bytes := '';
  P := Pos('\x', S);
  while P > 0 do begin
    Bytes := Bytes + Copy(S, 1, P - 1) + Chr(StrToIntDef('$' + Copy(S, P + 2, 2), 63));
    S := Copy(S, P + 4, Length(S));
    P := Pos('\x', S);
  end;
  Bytes := Bytes + S;
  Result := UTF8Decode(Bytes);
end;

function Quoted(S: String): String;
begin
  Result := '"' + S + '"';
end;

{ Between is the text after Before and up to After, or ''. }
function Between(S, Before, After: String): String;
var
  P: Integer;
begin
  Result := '';
  P := Pos(Before, S);
  if P = 0 then exit;
  S := Copy(S, P + Length(Before), Length(S));
  P := Pos(After, S);
  if P > 0 then Result := Copy(S, 1, P - 1);
end;

function Xml(S: String): String;
begin
  StringChangeEx(S, '&', '&amp;', True);
  StringChangeEx(S, '<', '&lt;', True);
  StringChangeEx(S, '>', '&gt;', True);
  StringChangeEx(S, '"', '&quot;', True);
  Result := S;
end;

function UnXml(S: String): String;
begin
  StringChangeEx(S, '&quot;', '"', True);
  StringChangeEx(S, '&lt;', '<', True);
  StringChangeEx(S, '&gt;', '>', True);
  StringChangeEx(S, '&amp;', '&', True);
  Result := S;
end;

function Param(Name, Default: String): String;
begin
  Result := ExpandConstant('{param:' + Name + '|' + Default + '}');
end;

{ ---- the service ---- }

function ServicePath: String;
begin
  if not RegQueryStringValue(HKLM, 'SYSTEM\CurrentControlSet\Services\' + Service, 'ImagePath', Result) then
    Result := '';
  StringChangeEx(Result, '"', '', True);
end;

function ServiceState: String;
var
  Lines: TArrayOfString;
  Errors: String;
  I: Integer;
begin
  Result := 'NONE';
  if Ask(ExpandConstant('{sys}\sc.exe'), 'query ' + Service, Lines, Errors) <> 0 then exit;
  { "STATE : 4 RUNNING": the number is the same in every language. }
  for I := 0 to GetArrayLength(Lines) - 1 do
    if (Pos('STATE', Lines[I]) > 0) or (Pos(': 1  ', Lines[I]) > 0) or (Pos(': 4  ', Lines[I]) > 0) then begin
      if Pos(': 1 ', Lines[I]) > 0 then Result := 'STOPPED'
      else if Pos(': 4 ', Lines[I]) > 0 then Result := 'RUNNING'
      else Result := 'CHANGING';
      exit;
    end;
end;

{ StopService waits until the program has really let go of the records. }
function StopService: Boolean;
var
  I: Integer;
  State: String;
begin
  State := ServiceState;
  Result := (State = 'NONE') or (State = 'STOPPED');
  if Result then exit;
  Tool('sc.exe', 'stop ' + Service);
  for I := 1 to 120 do begin
    Sleep(500);
    State := ServiceState;
    if (State = 'STOPPED') or (State = 'NONE') then begin
      Sleep(500);
      Result := True;
      exit;
    end;
    { One that was waiting to be started again after a crash. }
    if I mod 20 = 0 then Tool('sc.exe', 'stop ' + Service);
  end;
  Say('service did not stop: ' + State);
end;

{ StartService starts it and waits for our own program to answer. }
function StartService(OnPort: Integer; Old: Boolean): Boolean;
var
  Lines: TArrayOfString;
  Errors, Any: String;
begin
  Tool('sc.exe', 'start ' + Service);
  if Old then Any := ' -old';
  Result := Ask(Hms, 'setup wait' + Any + ' -port ' + IntToStr(OnPort) + ' -for ' + Param('WAIT', '180') + 's', Lines, Errors) = 0;
  if Result then Address := Value(Lines, 'address');
  Say('started=' + Num(Result) + ' port=' + IntToStr(OnPort) + ' address=' + Address);
end;

{ ---- what is here already ---- }

{ ReadOld finds an installation from any earlier way of installing: this
  setup, or install.ps1 with everything in C:\HMS. }
procedure ReadOld;
var
  Path, Text, Line: String;
  Raw: AnsiString;
  Lines: TArrayOfString;
  I: Integer;
begin
  OldPort := 8080;
  RegQueryStringValue(HKLM, Key, 'DataDir', DataDir);
  Path := ServicePath;
  if (Path <> '') and FileExists(Path) then begin
    OldDir := ExtractFileDir(Path);
    if LoadStringFromFile(ChangeFileExt(Path, '.xml'), Raw) then begin
      Text := UTF8Decode(Raw);
      Line := UnXml(Between(Text, '<arguments>', '</arguments>'));
      I := StrToIntDef(Between(Line + ' ', '-listen :', ' '), 0);
      if I > 0 then OldPort := I;
      Line := Between(Line, '-data "', '"');
      StringChangeEx(Line, '%BASE%', OldDir, True);
      if Line <> '' then DataDir := Line;
      { Keep what an operator set, such as HMS_UPDATE_TIME. The example in
        the comment of an old file is not a setting. }
      Text := Between(Text, '<service>', '</service>');
      Lines := StringSplit(Text, [#10], stExcludeEmpty);
      for I := 0 to GetArrayLength(Lines) - 1 do
        if Pos('<env ', Trim(Lines[I])) = 1 then
          OldEnv := OldEnv + '  ' + Trim(Lines[I]) + #13#10;
    end;
  end;
  if (DataDir = '') and FileExists(ExpandConstant('{sd}\HMS\data\hotel.db')) then
    DataDir := ExpandConstant('{sd}\HMS\data');
  if DataDir = '' then
    DataDir := Root + '\data';
  RegQueryStringValue(HKLM, Listed, 'DisplayVersion', OldVersion);
  Say('data=' + DataDir + ' program=' + OldDir + ' port=' + IntToStr(OldPort));
end;

{ Look asks hms.exe what the records hold. False: they can't be read. }
function LookAtData: Boolean;
var
  Lines: TArrayOfString;
  Errors, S: String;
  B: Cardinal;
begin
  Result := True;
  if not FileExists(DataDir + '\hotel.db') then exit;
  Result := Ask(Hms, 'setup look -data ' + Quoted(DataDir), Lines, Errors) = 0;
  if not Result then begin
    Say('records could not be read: ' + Errors);
    exit;
  end;
  Found := Value(Lines, 'exists') = '1';
  Linked := Value(Lines, 'linked') = '1';
  Restoring := Value(Lines, 'restoring') = '1';
  ShiftOpen := Value(Lines, 'shift') = '1';
  Staff := StrToIntDef(Value(Lines, 'staff'), 0);
  HotelName := Letters(Value(Lines, 'hotel'));
  FoundBuild := StrToInt64Def(Value(Lines, 'build'), 0);
  if RegQueryDWordValue(HKLM, Key, 'Build', B) and (OldDir <> '') and (B > FoundBuild) then
    FoundBuild := B;
  if Value(Lines, 'newer') = '1' then FoundBuild := 2147483647;
  S := 'linked=' + Num(Linked) + ' restoring=' + Num(Restoring) + ' shift=' + Num(ShiftOpen);
  Say('records found: ' + S + ' build=' + IntToStr(FoundBuild));
end;

{ NeedConnect: a computer that is connected never needs another code. }
function NeedConnect: Boolean;
begin
  Result := (not Linked or Restoring) and not Connected;
end;

function InitializeSetup: Boolean;
var
  Free, All: Int64;
begin
  Result := False;
  if GetSpaceOnDisk64(ExpandConstant('{sd}'), Free, All) and (Free < Int64(1024) * MB) then begin
    Say('stopped: disk full');
    SuppressibleMsgBox('This computer''s disk is almost full: ' + IntToStr(Free div MB) + ' MB is free, and GHMS needs 1,000 MB.' + #13#10#13#10 +
      'Empty the Recycle Bin or move some files away, then open this file again. Nothing on this computer was changed.', mbError, MB_OK, IDOK);
    exit;
  end;
  ExtractTemporaryFile('hms.exe');
  ReadOld;
  if not LookAtData then begin
    SuppressibleMsgBox('There are hotel records on this computer, but they can''t be read:' + #13#10 + DataDir + #13#10#13#10 +
      'Nothing was changed. Don''t delete that folder. Contact us on ghms.ng/contact and we will help you.', mbError, MB_OK, IDOK);
    exit;
  end;
  if FoundBuild > {#Build} then begin
    Say('stopped: a newer version is here');
    SuppressibleMsgBox('This computer already has a newer version of GHMS than this file. Nothing was changed.' + #13#10#13#10 +
      'To repair it, download the newest file from your owner dashboard: Settings, Hotel computer.', mbInformation, MB_OK, IDOK);
    exit;
  end;
  Port := OldPort;
  Result := True;
end;

{ ---- the icon ---- }

{ NameShortcut asks hms.exe what Windows can call the hotel. Another program's
  icon of the same name is left alone. }
procedure NameShortcut;
var
  Lines: TArrayOfString;
  Errors, Before: String;
begin
  Shortcut := '';
  if Ask(Hms, 'setup icon -data ' + Quoted(DataDir), Lines, Errors) = 0 then Shortcut := Letters(Value(Lines, 'label'));
  if Shortcut = '' then Shortcut := 'GHMS hotel system';
  { Windows remembers a picture by the name of its file: other letters, other file. }
  IconFile := 'hotel-' + Value(Lines, 'initials') + '.ico';
  if not RegQueryStringValue(HKLM, Key, 'Shortcut', Before) then Before := '';
  if (CompareText(Before, Shortcut) <> 0) and (CompareText(Before, Shortcut + ' - GHMS') <> 0) and FileExists(ExpandConstant('{commondesktop}\') + Shortcut + '.lnk') then
    Shortcut := Shortcut + ' - GHMS'
  else if CompareText(Before, Shortcut + ' - GHMS') = 0 then
    Shortcut := Before;
  Say('icon=' + Shortcut);
end;

function HotelLabel(Unused: String): String;
begin
  if Shortcut = '' then NameShortcut;
  Result := Shortcut;
end;

function HotelIcon(Unused: String): String;
begin
  if Shortcut = '' then NameShortcut;
  Result := IconFile;
end;

{ MakeIcon draws the hotel's initials, or uses GHMS's own icon. }
procedure MakeIcon;
var
  Lines: TArrayOfString;
  Errors, App: String;
begin
  App := ExpandConstant('{app}');
  if Ask(Hms, 'setup icon -data ' + Quoted(DataDir) + ' -to ' + Quoted(App + '\' + HotelIcon('')), Lines, Errors) <> 0 then
    FileCopy(App + '\ghms.ico', App + '\' + IconFile, False);
end;

procedure DropShortcut(Name: String);
begin
  if Name = '' then exit;
  DeleteFile(ExpandConstant('{commondesktop}\') + Name + '.lnk');
  DeleteFile(ExpandConstant('{commonprograms}\GHMS\') + Name + '.lnk');
end;

{ OneShortcut leaves one icon: the new one when the update worked, else the
  one that was there. }
procedure OneShortcut(Worked: Boolean);
var
  Before: String;
  Rec: TFindRec;
begin
  if Worked and FindFirst(ExpandConstant('{app}\hotel-*.ico'), Rec) then
    try
      repeat
        if CompareText(Rec.Name, IconFile) <> 0 then DeleteFile(ExpandConstant('{app}\') + Rec.Name);
      until not FindNext(Rec);
    finally
      FindClose(Rec);
    end;
  if not RegQueryStringValue(HKLM, Key, 'Shortcut', Before) then Before := FirstLabel;
  if CompareText(Before, Shortcut) <> 0 then begin
    if Worked then DropShortcut(Before)
    else if OldDir <> '' then DropShortcut(Shortcut);
  end;
  if Worked then RegWriteStringValue(HKLM, Key, 'Shortcut', Shortcut);
end;

{ ---- pages ---- }

function Words(Parent: TWinControl; X, Y, W: Integer; S: String): TNewStaticText;
begin
  Result := TNewStaticText.Create(WizardForm);
  Result.Parent := Parent;
  Result.AutoSize := False;
  Result.WordWrap := True;
  Result.ShowAccelChar := False;
  Result.StyleElements := [seClient, seBorder]; { our colours, not the style's }
  Result.SetBounds(X, Y, W, ScaleY(18));
  Result.Caption := S;
end;

{ Mark says good, look at this, wrong, or not yet: a sign and a colour, for
  people who don't see colours. }
procedure Mark(L: TNewStaticText; State: Integer);
begin
  case State of
    1: begin L.Caption := #$2713; L.Font.Color := Green; end;
    2: begin L.Caption := '!'; L.Font.Color := Amber; end;
    3: begin L.Caption := #$2715; L.Font.Color := Red; end;
  else
    begin L.Caption := #$2022; L.Font.Color := Grey; end;
  end;
end;

procedure Line(N, State: Integer; S: String);
begin
  Mark(Marks[N], State);
  Says[N].Caption := S;
  Say('check ' + IntToStr(N) + '=' + IntToStr(State) + ' ' + S);
end;

{ PublicWifi names the networks Windows treats as strangers' ones: staff
  phones can't reach this computer there. }
function PublicWifi: String;
var
  Lines: TArrayOfString;
  Errors: String;
  I: Integer;
begin
  Result := '';
  if Ask(ExpandConstant('{sys}\WindowsPowerShell\v1.0\powershell.exe'),
    '-NoProfile -NonInteractive -Command "Get-NetConnectionProfile | Where-Object { $_.NetworkCategory -eq ''Public'' } | ForEach-Object { $_.Name }"', Lines, Errors) = 0 then
    for I := 0 to GetArrayLength(Lines) - 1 do
      if Trim(Lines[I]) <> '' then begin
        if Result <> '' then Result := Result + ', ';
        Result := Result + Trim(Lines[I]);
      end;
  Say('public networks: ' + Result);
end;

{ OpenWifi: the owner said that the public network is the hotel's own. }
function OpenWifi: Boolean;
begin
  Result := (WifiNames <> '') and Pc.Values[WifiAt];
end;

{ AllowPhones: the owner agreed to the firewall rules, now or before. }
function AllowPhones: Boolean;
var
  V: Cardinal;
begin
  if PhonesAt >= 0 then Result := Pc.Values[PhonesAt]
  else Result := not RegQueryDWordValue(HKLM, Key, 'Phones', V) or (V <> 0);
end;

function Replacing: Boolean;
begin
  Result := Replace.Checked and not Restoring;
end;

function WindowsName: String;
var
  V: TWindowsVersion;
  S: String;
begin
  GetWindowsVersionEx(V);
  if V.Major = 10 then begin
    if V.Build >= 22000 then Result := 'Windows 11' else Result := 'Windows 10';
    if V.ProductType <> VER_NT_WORKSTATION then Result := 'Windows Server';
  end else Result := 'Windows ' + IntToStr(V.Major);
  if RegQueryStringValue(HKLM, 'SOFTWARE\Microsoft\Windows NT\CurrentVersion', 'DisplayVersion', S) then Result := Result + ' ' + S;
end;

{ CheckComputer looks at everything that could go wrong, before anything is
  changed, and says what to do about it. }
procedure CheckComputer;
var
  Lines: TArrayOfString;
  Errors, S, Net: String;
  Free, All: Int64;
  I, Memory, Worst: Integer;
begin
  for I := 0 to GetArrayLength(Marks) - 1 do Mark(Marks[I], 0);
  Says[0].Caption := 'Windows';
  Says[1].Caption := 'Room on the disk';
  Says[2].Caption := 'Memory';
  Says[3].Caption := 'Internet';
  Says[4].Caption := 'Connection for the staff app';
  Says[5].Caption := 'Hotel records';
  Advice.Caption := 'Checking ...';
  Advice.Font.Color := Grey;
  Again.Visible := False;
  WizardForm.NextButton.Enabled := False;
  WizardForm.Refresh;
  Ask(Hms, 'setup check -data ' + Quoted(DataDir) + ' -port ' + IntToStr(Port) + ' -cloud ' + Param('CLOUD', '{#Cloud}'), Lines, Errors);
  Advice.Caption := '';
  Worst := 1;

  Line(0, 1, WindowsName + ', 64-bit. You are an administrator.');
  if GetSpaceOnDisk64(ExpandConstant('{sd}'), Free, All) then begin
    S := IntToStr(Free div (Int64(1024) * MB)) + ' GB free on the disk';
    if Free < Int64(5 * 1024) * MB then begin
      Worst := 2;
      Line(1, 2, S + ', which is not much');
      Advice.Caption := 'GHMS fits, but this disk will soon be full. Empty the Recycle Bin or move photos and videos away this week.';
    end else
      Line(1, 1, S);
  end;
  Memory := StrToIntDef(Value(Lines, 'memory_mb'), 0);
  S := IntToStr((Memory + 512) div 1024) + ' GB of memory';
  if (Memory > 0) and (Memory < 3500) then Line(2, 2, S + ': it works, but may be slow with many programs open')
  else Line(2, 1, S);

  Net := Value(Lines, 'net');
  if Net = 'ok' then
    Line(3, 1, 'The internet works and ghms.ng answers')
  else if not NeedConnect then
    Line(3, 2, 'ghms.ng can''t be reached now. That is fine: this hotel is connected already.')
  else begin
    Worst := 2;
    if Net = 'no_internet' then begin
      Line(3, 3, 'No internet');
      Advice.Caption := 'Connect the Wi-Fi or the cable, open any website to see that it works, then press Check again.';
    end else if Net = 'clock' then begin
      Line(3, 3, 'This computer''s date or time is wrong');
      Advice.Caption := 'Right-click the clock, choose "Adjust date and time", set it to West Central Africa and the right time, then press Check again.';
    end else begin
      Line(3, 3, 'ghms.ng can''t be reached');
      Advice.Caption := 'If your Wi-Fi asks you to sign in first, open a browser and do that. If other websites work, wait a few minutes. Then press Check again.';
    end;
  end;

  if OldDir <> '' then
    Line(4, 1, 'The staff app keeps its address, number ' + IntToStr(Port))
  else if Value(Lines, 'busy') <> '' then
    Line(4, 1, 'Another program (' + Value(Lines, 'busy') + ') uses number 8080, so GHMS takes ' + Value(Lines, 'port'))
  else
    Line(4, 1, 'The staff app can use its usual address, number ' + IntToStr(Port));

  S := Value(Lines, 'records');
  if S = 'damaged' then begin
    Worst := 3;
    Line(5, 3, 'The hotel''s records on this computer are damaged');
    Advice.Caption := 'Setup changes nothing now. Don''t delete any folder. Contact us on ghms.ng/contact and we will help you bring the records back.';
  end else if Found then begin
    if HotelName <> '' then S := 'The records of ' + HotelName else S := 'This hotel''s records';
    if OldDir <> '' then Line(5, 1, S + ' are in good order. They are copied first.')
    else Line(5, 1, S + ' are here and in good order');
  end else
    Line(5, 1, 'No hotel records here yet: a clean start');

  if Worst = 3 then Advice.Font.Color := Red else Advice.Font.Color := Amber;
  if Advice.Caption = '' then begin
    Advice.Caption := 'This computer is ready for GHMS.';
    Advice.Font.Color := Green;
  end;
  Again.Visible := Worst > 1;
  WizardForm.NextButton.Enabled := Worst < 3;
end;

procedure AgainClick(Sender: TObject);
begin
  CheckComputer;
end;

procedure ShowPwClick(Sender: TObject);
begin
  Code.Edits[1].Password := not ShowPw.Checked;
  Code.Edits[2].Password := not ShowPw.Checked;
end;

procedure DashClick(Sender: TObject);
var
  N: Integer;
begin
  ShellExecAsOriginalUser('open', 'https://ghms.ng/owner/', '', '', SW_SHOWNORMAL, ewNoWait, N);
end;

{ Stage moves the bar after the files are copied, and ticks what is done. }
procedure Stage(Done, Of100: Integer; Doing: String);
var
  I: Integer;
begin
  for I := 0 to GetArrayLength(DoneMarks) - 1 do
    if I < Done then Mark(DoneMarks[I], 1);
  Bar.Position := Of100;
  Percent.Caption := IntToStr(Of100) + '%';
  if Doing <> '' then WizardForm.StatusLabel.Caption := Doing;
  WizardForm.Refresh;
end;

{ Copying is the first 60 of the 100; starting the program is the rest. }
procedure CurInstallProgressChanged(CurProgress, MaxProgress: Integer);
begin
  if MaxProgress > 0 then begin
    Bar.Position := Int64(CurProgress) * 60 div MaxProgress;
    Percent.Caption := IntToStr(Bar.Position) + '%';
  end;
end;

{ Draw adds what the pages have besides Inno's own parts. }
procedure Draw;
var
  Names: TArrayOfString;
  I, Y, W, Row: Integer;
  Page: TWinControl;
begin
  WizardForm.WelcomeLabel1.Font.Color := Night;
  WizardForm.FinishedHeadingLabel.Font.Color := Night;
  WizardForm.PageNameLabel.Font.Color := Night;
  WizardForm.PageNameLabel.Font.Size := WizardForm.PageNameLabel.Font.Size + 3;
  WizardForm.PageNameLabel.StyleElements := [seClient, seBorder];
  WizardForm.PageNameLabel.SetBounds(WizardForm.InnerNotebook.Left, ScaleY(12), WizardForm.PageNameLabel.Width, ScaleY(26));
  WizardForm.PageDescriptionLabel.SetBounds(WizardForm.InnerNotebook.Left, ScaleY(38), WizardForm.PageDescriptionLabel.Width, ScaleY(18));
  WizardForm.WelcomeLabel1.StyleElements := [seClient, seBorder];
  WizardForm.FinishedHeadingLabel.StyleElements := [seClient, seBorder];

  StepNote := Words(WizardForm, ScaleX(20), WizardForm.NextButton.Top + ScaleY(4), ScaleX(200), '');
  StepNote.Font.Color := Grey;

  { what it is, in three lines }
  Names := ['Works without internet, and catches up by itself', 'Your records stay here, with a copy on ghms.ng', 'Staff use it from this computer and from their phones'];
  if OldDir = '' then for I := 0 to 2 do begin
    Y := WizardForm.WelcomeLabel2.Top + WizardForm.WelcomeLabel2.Height - ScaleY(112) + I * ScaleY(26);
    Advice := Words(WizardForm.WelcomePage, WizardForm.WelcomeLabel2.Left, Y, ScaleX(18), '');
    Advice.Font.Style := [fsBold];
    Mark(Advice, 1);
    Words(WizardForm.WelcomePage, WizardForm.WelcomeLabel2.Left + ScaleX(22), Y, WizardForm.WelcomeLabel2.Width - ScaleX(22), Names[I]);
  end;
  WizardForm.WelcomeLabel2.Height := WizardForm.WelcomeLabel2.Height - ScaleY(120);

  { the system check }
  W := Pc.SurfaceWidth;
  Row := ScaleY(22);
  SetArrayLength(Marks, 6);
  SetArrayLength(Says, 6);
  for I := 0 to 5 do begin
    Marks[I] := Words(Pc.Surface, 0, I * Row, ScaleX(18), '');
    Marks[I].Font.Style := [fsBold];
    Says[I] := Words(Pc.Surface, ScaleX(22), I * Row, W - ScaleX(22), '');
  end;
  Advice := Words(Pc.Surface, ScaleX(22), 6 * Row + ScaleY(4), W - ScaleX(132), '');
  Advice.Height := ScaleY(46);
  Again := TNewButton.Create(WizardForm);
  Again.Parent := Pc.Surface;
  Again.SetBounds(W - ScaleX(100), 6 * Row + ScaleY(4), ScaleX(100), WizardForm.NextButton.Height);
  Again.Caption := 'Check &again';
  Again.Visible := False;
  Again.OnClick := @AgainClick;
  Pc.SubCaptionLabel.Visible := False;
  Y := 6 * Row + ScaleY(50);
  Pc.CheckListBox.SetBounds(0, Y, W, Pc.SurfaceHeight - Y);
  Pc.CheckListBox.BorderStyle := bsNone;
  Pc.CheckListBox.Visible := (WifiAt >= 0) or (PhonesAt >= 0) or (OldDir = '');

  { connecting }
  Code.Edits[0].Font.Size := Code.Edits[0].Font.Size + 4;
  Code.Edits[0].Font.Style := [fsBold];
  Code.Edits[0].MaxLength := 20;
  DashLink := Words(Code.Surface, W - ScaleX(170), Code.PromptLabels[0].Top, ScaleX(170), 'Open my owner dashboard');
  DashLink.Alignment := taRightJustify;
  DashLink.Font.Color := $B7501D;
  DashLink.Font.Style := [fsUnderline];
  DashLink.Cursor := crHand;
  DashLink.OnClick := @DashClick;
  DashLink.Visible := Code.Edits[0].Visible;
  Y := Code.Edits[0].Top + ScaleY(36);
  if Code.Edits[1].Visible then begin
    for I := 1 to 2 do begin
      Code.PromptLabels[I].Top := Y;
      Code.Edits[I].Top := Y + ScaleY(18);
      Y := Y + ScaleY(50);
    end;
    ShowPw := TNewCheckBox.Create(WizardForm);
    ShowPw.Parent := Code.Surface;
    ShowPw.SetBounds(0, Y - ScaleY(2), W, ScaleY(20));
    ShowPw.Caption := 'S&how the password';
    ShowPw.OnClick := @ShowPwClick;
    Y := Y + ScaleY(28);
  end else
    Y := Code.PromptLabels[1].Top + ScaleY(34);
  Replace := TNewCheckBox.Create(WizardForm);
  Replace.Parent := Code.Surface;
  Replace.SetBounds(0, Y, W, ScaleY(20));
  Replace.Caption := '&Replacing a computer that broke: bring back the hotel''s records';
  Replace.Checked := Restoring or (Param('RESTORE', '0') = '1');
  Replace.Visible := NeedConnect and not Restoring and not Found;

  { installing }
  Page := WizardForm.InstallingPage;
  WizardForm.FilenameLabel.Visible := False;
  WizardForm.ProgressGauge.Visible := False;
  Percent := Words(Page, WizardForm.ProgressGauge.Left + WizardForm.ProgressGauge.Width - ScaleX(50), WizardForm.StatusLabel.Top, ScaleX(50), '0%');
  Percent.Alignment := taRightJustify;
  Percent.Font.Style := [fsBold];
  WizardForm.StatusLabel.Width := WizardForm.ProgressGauge.Width - ScaleX(56);
  Bar := TNewProgressBar.Create(WizardForm);
  Bar.Parent := Page;
  Bar.SetBounds(WizardForm.ProgressGauge.Left, WizardForm.StatusLabel.Top + ScaleY(24), WizardForm.ProgressGauge.Width, ScaleY(12));
  Bar.Max := 100;
  Names := ['The program is on this computer', 'Only this hotel can open its records', 'GHMS starts by itself with Windows', 'The hotel system is running'];
  SetArrayLength(DoneMarks, 4);
  SetArrayLength(DoneSays, 4);
  for I := 0 to 3 do begin
    Y := Bar.Top + ScaleY(34) + I * ScaleY(26);
    DoneMarks[I] := Words(Page, WizardForm.ProgressGauge.Left, Y, ScaleX(18), '');
    DoneMarks[I].Font.Style := [fsBold];
    DoneSays[I] := Words(Page, WizardForm.ProgressGauge.Left + ScaleX(22), Y, W - ScaleX(22), Names[I]);
    Mark(DoneMarks[I], 0);
  end;

  { the last page }
  Qr := TBitmapImage.Create(WizardForm);
  Qr.Parent := WizardForm.FinishedPage;
  Qr.Stretch := True;
  Qr.Visible := False;
  QrSays := Words(WizardForm.FinishedPage, 0, 0, ScaleX(200), '');
  QrSays.Visible := False;
end;

procedure InitializeWizard;
var
  What: String;
  V: Cardinal;
begin
  if OldDir <> '' then begin
    if HotelName <> '' then What := HotelName + ' is' else What := 'GHMS is';
    if HotelName <> '' then WizardForm.WelcomeLabel1.Caption := HotelName else WizardForm.WelcomeLabel1.Caption := 'Update GHMS';
    WizardForm.WelcomeLabel2.Caption := What + ' already on this computer. Setup will bring the program up to date and check that it works. ' +
      'Your rooms, bookings, bills and staff logins stay as they are, and a copy of them is made first.' + #13#10#13#10 +
      'Staff can''t use the system for a minute or two. Press Next to start.';
  end else if Linked and not Restoring then
    WizardForm.WelcomeLabel2.Caption := 'The records of ' + HotelName + ' are still on this computer. Setup will put the program back and use them. You don''t need a code.'
  else
    WizardForm.WelcomeLabel2.Caption := 'Setup puts the hotel system on this computer and connects it to your hotel on ghms.ng. It takes a few minutes.' + #13#10#13#10 + 'You need the connection code from your owner dashboard: Settings, Hotel computer.';

  Pc := CreateInputOptionPage(wpWelcome, 'Is this computer ready?', 'Setup looked at it. Nothing has been changed yet.', '', False, False);
  PhonesAt := -1;
  WifiAt := -1;
  if OldDir = '' then begin
    WifiAt := WifiAt + 1;
    Pc.Add('Keep this computer awake while it is plugged in, so that guests can always book online.');
    Pc.Values[0] := Param('SLEEP', '1') = '1';
  end;
  if not RegQueryDWordValue(HKLM, Key, 'Phones', V) then V := 2;
  if (OldDir = '') or (V = 0) then begin
    WifiAt := WifiAt + 1;
    PhonesAt := WifiAt;
    Pc.Add('Let staff phones on the hotel''s own network open the staff app. This adds two rules to the Windows Firewall.');
    Pc.Values[PhonesAt] := Param('PHONES', Num(V <> 0)) = '1';
  end;
  { Asked again on every update until it is yes: this is what the last page
    promises to someone whose staff phones can't connect. }
  WifiNames := PublicWifi;
  if WifiNames <> '' then begin
    WifiAt := WifiAt + 1;
    Pc.Add('"' + WifiNames + '" is the hotel''s own network. Windows calls it public now and blocks staff phones on it. Leave this empty if strangers use it too.');
    Pc.Values[WifiAt] := Param('PRIVATE', '0') = '1';
  end;

  Code := CreateInputQueryPage(Pc.ID, 'Connect to your hotel',
    'The code is in your owner dashboard on ghms.ng: Settings, Hotel computer.', '');
  Code.Add('Connection code, like ABCD-EFGH', False);
  Code.Add('Choose a password for your first login, admin (8 letters or more)', True);
  Code.Add('Type the password again', True);
  if Restoring then begin
    { It is connected already; only the records are missing. }
    Code.Edits[0].Visible := False;
    Code.PromptLabels[0].Caption := 'This computer is connected to ' + HotelName + '. Setup will bring its records again.';
  end;
  if (Staff > 0) and not Restoring then begin
    Code.Edits[1].Visible := False;
    Code.Edits[2].Visible := False;
    Code.PromptLabels[1].Caption := 'Your staff logins are on this computer already and stay as they are.';
    Code.PromptLabels[2].Visible := False;
  end;
  Working := CreateOutputMarqueeProgressPage('Connecting to your hotel', 'This can take a few minutes on a slow line.');
  Draw;
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := False;
  if PageID = Code.ID then Result := not NeedConnect;
end;

{ ---- connecting ---- }

function WhyText(N: Integer): String;
begin
  case N of
    10: Result := 'That code isn''t right. Look at it again in your owner dashboard: Settings, Hotel computer. It has eight letters and numbers.';
    11: Result := 'That code has been used already. A code works once. Get a new one in your owner dashboard: Settings, Hotel computer.';
    12: Result := 'That code is more than 24 hours old. Get a new one in your owner dashboard: Settings, Hotel computer.';
    13: Result := 'This computer has no internet. Check the Wi-Fi or the cable, open any website to see that it works, then try again.';
    14: Result := 'This computer can''t reach ghms.ng. If your Wi-Fi asks you to sign in first, open a browser and do that. If other websites work, wait a few minutes and try again.';
    15: Result := 'This computer''s date or time is wrong, so your bookings would get the wrong days. Right-click the clock, choose "Adjust date and time", set it to West Central Africa and the right time, then try again.';
    16: Result := 'There are hotel records on this computer already, so another hotel''s records can''t be brought here. Nothing was changed.';
    17: Result := 'The password is too short. Use 8 letters or more.';
    18: Result := 'This computer is connected, but the hotel''s records did not all arrive. Your code is not wasted. Check the internet and try again.';
    19: Result := 'There were too many tries. Wait ten minutes, then try again.';
  else
    Result := 'Setup could not connect this computer. Try again. If it keeps happening, contact us on ghms.ng/contact.';
  end;
end;

{ Connect runs "hms edge -setup-only". The code and password go in the
  environment of that one program: never on a command line, in a file or in
  the log. }
function Connect(TheCode, Password: String): Integer;
var
  Lines: TArrayOfString;
  Errors, Params: String;
  I: Integer;
begin
  Params := 'edge -data ' + Quoted(DataDir) + ' -backup-dir off -setup-only -cloud ' + Param('CLOUD', '{#Cloud}');
  if Replacing then Params := Params + ' -restore';
  SetEnvironmentVariable('HMS_SETUP_CODE', TheCode);
  SetEnvironmentVariable('HMS_SETUP_PASSWORD', Password);
  try
    Result := Ask(Hms, Params, Lines, Errors);
  finally
    SetEnvironmentVariable('HMS_SETUP_CODE', '');
    SetEnvironmentVariable('HMS_SETUP_PASSWORD', '');
  end;
  Say('connect=' + IntToStr(Result));
  if Result = 18 then Restoring := True;
  if Result <> 0 then begin
    Say('connect said: ' + Errors);
    RemoveDir(Root); { only if it is empty: as if nothing had been tried }
    exit;
  end;
  Connected := True;
  AdminName := 'admin';
  for I := 0 to GetArrayLength(Lines) - 1 do
    if Between(Lines[I], 'Sign in with username ', ' and the password') <> '' then
      AdminName := Between(Lines[I], 'Sign in with username ', ' and the password');
  LookAtData;
end;

{ LockData leaves the folder to Windows itself, which runs the service, and to
  administrators: it holds guests' names, phones and ID numbers. }
procedure LockData(Dir: String);
begin
  ForceDirectories(Dir);
  Tool('icacls.exe', Quoted(Dir) + ' /setowner *S-1-5-32-544 /T /C /Q');
  Tool('icacls.exe', Quoted(Dir) + ' /inheritance:r /grant:r *S-1-5-18:(OI)(CI)F *S-1-5-32-544:(OI)(CI)F /Q');
  Tool('icacls.exe', Quoted(Dir + '\*') + ' /reset /T /C /Q');
end;

function TryConnect: Boolean;
var
  N: Integer;
  Password: String;
begin
  Result := True;
  if not NeedConnect then exit;
  if Code.Edits[1].Visible then begin
    Password := Code.Values[1];
    if (Code.Edits[0].Visible) and (Trim(Code.Values[0]) = '') then begin
      MsgBox('Type the connection code. You find it in your owner dashboard on ghms.ng: Settings, Hotel computer.', mbInformation, MB_OK);
      Result := False;
      exit;
    end;
    if Length(Password) < 8 then begin
      MsgBox('Choose a password of 8 letters or more.', mbInformation, MB_OK);
      Result := False;
      exit;
    end;
    if Password <> Code.Values[2] then begin
      MsgBox('The two passwords are not the same. Type them again.', mbInformation, MB_OK);
      Result := False;
      exit;
    end;
  end;
  repeat
    Working.SetText('Connecting to ghms.ng ...', '');
    Working.Show;
    try
      Working.Animate;
      if not DirExists(DataDir) then LockData(ExtractFileDir(DataDir));
      N := Connect(Code.Values[0], Password);
    finally
      Working.Hide;
    end;
    if N = 0 then exit;
    if (N = 18) then Code.Edits[0].Visible := False;
  until TaskDialogMsgBox('Not connected yet', WhyText(N), mbError, MB_YESNO, ['Try again', 'Go back and change it'], 0) <> IDYES;
  Result := False;
end;

function NextButtonClick(PageID: Integer): Boolean;
begin
  Result := True;
  if WizardSilent then exit; { PrepareToInstall does it, and can say why not }
  if (PageID = wpWelcome) and (OldDir <> '') and ShiftOpen then
    Result := MsgBox('A cash shift is open at the hotel. Setup stops the system for a minute or two, and nobody can take a payment meanwhile. The shift itself is safe.' + #13#10#13#10 +
      'It is better to wait until the cashier has closed it. Go on anyway?', mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES
  else if PageID = Code.ID then
    Result := TryConnect;
end;

{ ---- installing ---- }

procedure CopyOld(Name: String);
begin
  if FileExists(OldDir + '\' + Name) then
    if not FileCopy(OldDir + '\' + Name, Root + '\previous\' + Name, False) then
      RaiseException('could not keep a copy of ' + Name);
end;

{ KeepNewest leaves the three newest copies made before updates. }
procedure KeepNewest;
var
  Rec: TFindRec;
  Names: TStringList;
begin
  Names := TStringList.Create;
  try
    Names.Sorted := True;
    if FindFirst(Root + '\before-updates\hotel-*.db', Rec) then
      try
        repeat Names.Add(Rec.Name); until not FindNext(Rec);
      finally
        FindClose(Rec);
      end;
    while Names.Count > 3 do begin
      DeleteFile(Root + '\before-updates\' + Names[0]);
      Names.Delete(0);
    end;
  finally
    Names.Free;
  end;
end;

{ PrepareToInstall runs before any file is replaced. What it returns is shown
  to the person, and nothing has changed. }
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Lines: TArrayOfString;
  Errors: String;
  N: Integer;
begin
  Result := '';
  if WizardSilent and NeedConnect then begin
    if not DirExists(DataDir) then LockData(ExtractFileDir(DataDir));
    N := Connect(GetEnv('HMS_SETUP_CODE'), GetEnv('HMS_SETUP_PASSWORD'));
    if N <> 0 then begin
      Result := WhyText(N);
      exit;
    end;
  end;
  if OldDir = '' then begin
    if Ask(Hms, 'setup port -port ' + IntToStr(Port), Lines, Errors) <> 0 then begin
      Result := 'Every connection setup could use on this computer is taken by other programs. Restart the computer and open this file again.';
      exit;
    end;
    N := StrToIntDef(Value(Lines, 'port'), Port);
    if N <> Port then Busy := Value(Lines, 'busy');
    Port := N;
    Say('port=' + IntToStr(Port) + ' busy=' + Busy);
    exit;
  end;

  if WizardSilent and ShiftOpen and (Param('INTERRUPT', '0') <> '1') then begin
    Say('stopped: a cash shift is open');
    Result := 'A cash shift is open. Close it first, or use /INTERRUPT=1.';
    exit;
  end;
  if not StopService then begin
    Tool('sc.exe', 'start ' + Service);
    Result := 'The hotel system could not be stopped for the update. Nothing was changed. Restart the computer and open this file again.';
    exit;
  end;
  Stopped := True;
  LockData(Root);
  try
    ForceDirectories(Root + '\previous');
    CopyOld('hms.exe');
    CopyOld('hms-service.exe');
    CopyOld('hms-service.xml');
    if Found then begin
      SafeCopy := Root + '\before-updates\hotel-' + GetDateTimeString('yyyymmdd-hhnnss', '-', '-') + '.db';
      if Ask(Hms, 'setup backup -data ' + Quoted(DataDir) + ' -to ' + Quoted(SafeCopy), Lines, Errors) <> 0 then
        RaiseException('no copy of the records: ' + Errors);
      Say('copy of the records: ' + SafeCopy);
      KeepNewest;
    end;
  except
    Say(GetExceptionMessage);
    StartService(OldPort, True);
    Stopped := False;
    Result := 'Setup could not make a copy of your records first, so it changed nothing. The hotel system is running as before. Check that the disk isn''t full, then try again.';
  end;
end;

procedure WriteService(Dir: String);
begin
  ForceDirectories(Root + '\logs');
  SaveStringToFile(Dir + '\hms-service.xml', UTF8Encode(
    '<service>' + #13#10 +
    '  <id>' + Service + '</id>' + #13#10 +
    '  <name>GHMS hotel system</name>' + #13#10 +
    '  <description>Runs the hotel''s front desk, bills and staff app. Works without internet.</description>' + #13#10 +
    '  <executable>%BASE%\hms.exe</executable>' + #13#10 +
    '  <arguments>edge -data "' + Xml(DataDir) + '" -listen :' + IntToStr(Port) + '</arguments>' + #13#10 +
    '  <workingdirectory>%BASE%</workingdirectory>' + #13#10 + OldEnv +
    '  <logpath>' + Xml(Root) + '\logs</logpath>' + #13#10 +
    '  <startmode>Automatic</startmode>' + #13#10 +
    '  <onfailure action="restart" delay="10 sec"/>' + #13#10 +
    '  <onfailure action="restart" delay="30 sec"/>' + #13#10 +
    '  <resetfailure>1 hour</resetfailure>' + #13#10 +
    '  <stoptimeout>30 sec</stoptimeout>' + #13#10 +
    '  <log mode="roll-by-size"><sizeThreshold>10240</sizeThreshold><keepFiles>8</keepFiles></log>' + #13#10 +
    '</service>' + #13#10), False);
end;

procedure PointServiceAt(Dir: String);
begin
  Tool('sc.exe', 'config ' + Service + ' start= auto binPath= "\"' + Dir + '\hms-service.exe\""');
end;

procedure CloseFirewall;
begin
  Tool('netsh.exe', 'advfirewall firewall delete rule name="GHMS hotel system"');
  Tool('netsh.exe', 'advfirewall firewall delete rule name="GHMS find on the network"');
  { the names install.ps1 used }
  Tool('netsh.exe', 'advfirewall firewall delete rule name="HMS hotel server"');
  Tool('netsh.exe', 'advfirewall firewall delete rule name="HMS local discovery"');
end;

procedure OpenFirewall;
begin
  CloseFirewall;
  if not AllowPhones then exit;
  Tool('netsh.exe', 'advfirewall firewall add rule name="GHMS hotel system" dir=in action=allow protocol=TCP localport=' + IntToStr(Port) + ' profile=private,domain');
  Tool('netsh.exe', 'advfirewall firewall add rule name="GHMS find on the network" dir=in action=allow protocol=UDP localport=5353 remoteip=localsubnet profile=private,domain');
end;

{ SleepAfter is the seconds until sleep on mains power, or -1. }
function SleepAfter(What: String): Integer;
var
  Lines, Hex: TArrayOfString;
  Errors: String;
  I, N, P: Integer;
begin
  Result := -1;
  if Ask(ExpandConstant('{sys}\powercfg.exe'), '/query SCHEME_CURRENT SUB_SLEEP ' + What, Lines, Errors) <> 0 then exit;
  { The last two numbers are "plugged in" and "on battery", in any language. }
  N := 0;
  for I := 0 to GetArrayLength(Lines) - 1 do begin
    P := Pos(': 0x', Lines[I]);
    if P > 0 then begin
      SetArrayLength(Hex, N + 1);
      Hex[N] := '$' + Trim(Copy(Lines[I], P + 4, 8));
      N := N + 1;
    end;
  end;
  if N >= 2 then Result := StrToIntDef(Hex[N - 2], -1);
end;

procedure StayAwake;
var
  S, H: Integer;
  Old: Cardinal;
begin
  { What it was is kept, for the day GHMS is removed. }
  if not RegQueryDWordValue(HKLM, Key, 'SleepAC', Old) then begin
    S := SleepAfter('STANDBYIDLE');
    H := SleepAfter('HIBERNATEIDLE');
    if S >= 0 then RegWriteDWordValue(HKLM, Key, 'SleepAC', S);
    if H >= 0 then RegWriteDWordValue(HKLM, Key, 'HibernateAC', H);
    Say('sleep was ' + IntToStr(S) + ' and ' + IntToStr(H));
  end;
  Tool('powercfg.exe', '/change standby-timeout-ac 0');
  Tool('powercfg.exe', '/change hibernate-timeout-ac 0');
end;

procedure SleepAgain;
var
  Old: Cardinal;
begin
  if RegQueryDWordValue(HKLM, Key, 'SleepAC', Old) then
    Tool('powercfg.exe', '/setacvalueindex SCHEME_CURRENT SUB_SLEEP STANDBYIDLE ' + IntToStr(Old));
  if RegQueryDWordValue(HKLM, Key, 'HibernateAC', Old) then
    Tool('powercfg.exe', '/setacvalueindex SCHEME_CURRENT SUB_SLEEP HIBERNATEIDLE ' + IntToStr(Old));
  Tool('powercfg.exe', '/setactive SCHEME_CURRENT');
  RegDeleteValue(HKLM, Key, 'SleepAC');
  RegDeleteValue(HKLM, Key, 'HibernateAC');
end;

procedure WriteShortcut;
begin
  SaveStringToFile(ExpandConstant('{app}\Open hotel system.url'), '[InternetShortcut]' + #13#10 + 'URL=http://localhost:' + IntToStr(Port) + '/' + #13#10, False);
  { install.ps1 put a file of this name on the desktop. }
  DeleteFile(ExpandConstant('{commondesktop}\Open hotel system.url'));
end;

{ LogTail is what the program said last, for the setup log only. }
procedure LogTail;
var
  Lines: TArrayOfString;
  I, N: Integer;
begin
  if not LoadStringsFromFile(Root + '\logs\hms-service.err.log', Lines) then exit;
  N := GetArrayLength(Lines);
  for I := 0 to N - 1 do
    if I >= N - 15 then Say('program said: ' + Lines[I]);
end;

{ PutBack returns to the program that was here, and starts it. The records
  stay as they are unless the old program can't open them; then the copy made
  before the update is used, and the newer file is kept beside it. }
function PutBack: Boolean;
var
  Aside: String;
  I: Integer;
  Ends: TArrayOfString;
begin
  Say('putting the old program back');
  StopService;
  FileCopy(Root + '\previous\hms.exe', OldDir + '\hms.exe', False);
  FileCopy(Root + '\previous\hms-service.exe', OldDir + '\hms-service.exe', False);
  FileCopy(Root + '\previous\hms-service.xml', OldDir + '\hms-service.xml', False);
  PointServiceAt(OldDir);
  Result := StartService(OldPort, True);
  if Result or (SafeCopy = '') then exit;
  Say('the old program did not start; using the copy of the records');
  StopService;
  Aside := DataDir + '\after-update-' + GetDateTimeString('yyyymmdd-hhnnss', '-', '-');
  ForceDirectories(Aside);
  Ends := ['', '-wal', '-shm'];
  for I := 0 to 2 do
    if FileExists(DataDir + '\hotel.db' + Ends[I]) then
      if not RenameFile(DataDir + '\hotel.db' + Ends[I], Aside + '\hotel.db' + Ends[I]) then exit;
  if not FileCopy(SafeCopy, DataDir + '\hotel.db', False) then exit;
  Result := StartService(OldPort, True);
end;

procedure Install;
var
  App: String;
  N: Integer;
begin
  App := ExpandConstant('{app}');
  LockData(Root);
  if CompareText(ExtractFileDir(DataDir), Root) <> 0 then LockData(DataDir);
  Stage(2, 70, 'Setting it to start with Windows ...');
  WriteService(App);
  if OldDir = '' then begin
    if ServicePath <> '' then PointServiceAt(App) { left by a program that was deleted by hand }
    else if not Exec(App + '\hms-service.exe', 'install', App, SW_HIDE, ewWaitUntilTerminated, N) then Say('service not installed');
  end else
    PointServiceAt(App);
  OpenFirewall;
  WriteShortcut;
  Stage(3, 82, 'Starting the hotel system ...');
  Finished := StartService(Port, False);
  if Finished then Stage(4, 100, 'Ready') else LogTail;
end;

procedure CurStepChanged(Step: TSetupStep);
var
  App: String;
begin
  if Step = ssInstall then NameShortcut;
  if Step <> ssPostInstall then exit;
  App := ExpandConstant('{app}');
  Stage(1, 62, 'Protecting the hotel''s records ...');
  Install;
  OneShortcut(Finished);
  if Finished then begin
    if AllowPhones then RegWriteDWordValue(HKLM, Key, 'Phones', 1) else RegWriteDWordValue(HKLM, Key, 'Phones', 0);
    RegWriteStringValue(HKLM, Key, 'DataDir', DataDir);
    RegWriteDWordValue(HKLM, Key, 'Port', Port);
    RegWriteDWordValue(HKLM, Key, 'Build', {#Build});
    if OpenWifi then
      Tool('WindowsPowerShell\v1.0\powershell.exe', '-NoProfile -NonInteractive -Command "Get-NetConnectionProfile | Where-Object { $_.NetworkCategory -eq ''Public'' } | Set-NetConnectionProfile -NetworkCategory Private"');
    if OldDir = '' then begin
      if Pc.Values[0] then StayAwake;
    end else if CompareText(OldDir, App) <> 0 then begin
      { The program has moved. The records stay where they were. }
      DeleteFile(OldDir + '\hms.exe');
      DeleteFile(OldDir + '\hms-service.exe');
      DeleteFile(OldDir + '\hms-service.xml');
    end;
    Say('result=ok');
    exit;
  end;
  if OldDir <> '' then begin
    Stage(3, 90, 'Putting the version from before back ...');
    RolledBack := PutBack;
    if RolledBack then
      Trouble := 'The new version did not start on this computer, so setup put the old one back. It is running, and your records are as they were.' + #13#10#13#10 +
        'You can go on working. Please tell us on ghms.ng/contact, so that we can help you with the update.'
    else
      Trouble := 'The new version did not start, and the old one is not answering either. Your records are safe.' + #13#10#13#10 +
        'Restart the computer. If the hotel system still doesn''t open, contact us on ghms.ng/contact.';
  end else
    Trouble := 'The hotel system was copied to this computer but did not start, so setup is removing it again. Your code is not wasted: open this file again and it will not ask for one.' + #13#10#13#10 +
      'Restart the computer first. An antivirus program can also be the cause. If it happens again, contact us on ghms.ng/contact.';
  Trouble := Trouble + #13#10#13#10 + 'What the program wrote is in ' + Root + '\logs.';
  Say('result=failed rolledback=' + Num(RolledBack));
end;

function Worked: Boolean;
begin
  Result := Finished;
end;

function StaffHere(Unused: String): String;
begin
  Result := 'http://localhost:' + IntToStr(Port) + '/';
end;

procedure CurPageChanged(PageID: Integer);
var
  S, Steps: String;
  Lines: TArrayOfString;
  Y, Size: Integer;
begin
  if NeedConnect or Connected then Steps := ' of 3' else Steps := ' of 2';
  StepNote.Caption := '';
  if PageID = Pc.ID then StepNote.Caption := 'Step 1' + Steps
  else if PageID = Code.ID then StepNote.Caption := 'Step 2' + Steps
  else if (PageID = wpInstalling) or (PageID = wpPreparing) then StepNote.Caption := 'Step ' + Copy(Steps, 5, 1) + Steps;
  if WizardSilent then exit;
  if PageID = Pc.ID then begin
    if NeedConnect then WizardForm.NextButton.Caption := SetupMessage(msgButtonNext) else WizardForm.NextButton.Caption := SetupMessage(msgButtonInstall);
    CheckComputer;
  end;
  if PageID = Code.ID then WizardForm.NextButton.Caption := SetupMessage(msgButtonInstall);
  if PageID <> wpFinished then exit;
  if HotelName <> '' then begin
    if OldDir <> '' then WizardForm.FinishedHeadingLabel.Caption := HotelName + ' is up to date'
    else WizardForm.FinishedHeadingLabel.Caption := HotelName + ' is ready';
  end;
  WizardForm.FinishedHeadingLabel.AdjustHeight;
  WizardForm.FinishedLabel.Top := WizardForm.FinishedHeadingLabel.Top + WizardForm.FinishedHeadingLabel.Height + ScaleY(12);
  if not Finished then begin
    WizardForm.FinishedHeadingLabel.Caption := 'The hotel system was not changed';
    if OldDir = '' then WizardForm.FinishedHeadingLabel.Caption := 'The hotel system did not start';
    WizardForm.FinishedLabel.Caption := Trouble;
    WizardForm.FinishedLabel.AdjustHeight;
    WizardForm.RunList.Visible := False;
    exit;
  end;
  S := 'Open it from "' + Shortcut + '" on the desktop.' + #13#10#13#10;
  if not AllowPhones then
    S := S + 'Staff phones can''t open the staff app, as you chose. Open this file again to change that.' + #13#10#13#10
  else if (WifiNames <> '') and not OpenWifi then
    S := S + 'Staff phones can''t connect yet: Windows treats "' + WifiNames + '" as a public network. Open this file again to change that.' + #13#10#13#10
  else if Address <> '' then
    S := S + 'On staff phones on the hotel Wi-Fi, open ' + Address + #13#10#13#10
  else
    S := S + 'This computer isn''t on a network yet. When it is, its address for staff phones is under Hotel PC in the staff app.' + #13#10#13#10;
  if Connected and (AdminName <> '') and Code.Edits[1].Visible then
    S := S + 'First login: ' + AdminName + ', with the password you chose.' + #13#10#13#10;
  if Busy <> '' then
    S := S + 'Another program (' + Busy + ') uses the usual number 8080, so this hotel uses ' + IntToStr(Port) + '.' + #13#10#13#10;
  if Connected and Replace.Checked then
    S := S + 'Your records are back. Staff logins are not kept on ghms.ng: add each person again under Setup, Staff.'
  else if OldDir = '' then S := S + 'Next: add your rooms in the staff app, under Setup.';
  WizardForm.FinishedLabel.Caption := Trim(S);
  WizardForm.FinishedLabel.AdjustHeight;
  Y := WizardForm.FinishedLabel.Top + WizardForm.FinishedLabel.Height + ScaleY(10);
  Size := ScaleY(118);
  { The phone code, where it can work and there is room for it. }
  if AllowPhones and (Address <> '') and ((WifiNames = '') or OpenWifi) and (Y + Size + ScaleY(36) < WizardForm.FinishedPage.Height) then
    if Ask(Hms, 'setup qr -text ' + Quoted(Address) + ' -to ' + Quoted(ExpandConstant('{tmp}\phones.png')), Lines, S) = 0 then begin
      Qr.PngImage.LoadFromFile(ExpandConstant('{tmp}\phones.png'));
      Qr.SetBounds(WizardForm.FinishedLabel.Left - ScaleX(6), Y, Size, Size);
      Qr.Visible := True;
      QrSays.SetBounds(WizardForm.FinishedLabel.Left + Size + ScaleX(6), Y + ScaleY(36), WizardForm.FinishedLabel.Width - Size - ScaleX(6), ScaleY(60));
      QrSays.Caption := 'Or point a staff phone''s camera at this code. The phone must be on the hotel Wi-Fi.';
      QrSays.Visible := True;
      Y := Y + Size + ScaleY(4);
    end;
  WizardForm.RunList.Top := Y;
end;

function GetCustomSetupExitCode: Integer;
begin
  Result := 0;
  if (Trouble <> '') and RolledBack then Result := 31
  else if Trouble <> '' then Result := 30;
end;

{ Leaving: a program that never started is taken away again. }
procedure DeinitializeSetup;
var
  N: Integer;
  App: String;
begin
  if Trouble = '' then begin
    { Cancelled after the old program was stopped: start it again. }
    if Stopped and not Finished then StartService(OldPort, True);
    exit;
  end;
  App := ExpandConstant('{autopf64}\GHMS');
  if OldDir = '' then
    Exec(App + '\unins000.exe', '/VERYSILENT /SUPPRESSMSGBOXES /NORESTART', '', SW_HIDE, ewWaitUntilTerminated, N)
  else begin
    if CompareText(OldDir, App) <> 0 then begin
      { It ran from another folder, as before: leave no second program. }
      DelTree(App, True, True, True);
      DropShortcut(FirstLabel);
      DropShortcut(Shortcut);
      DelTree(ExpandConstant('{commonprograms}\GHMS'), True, True, True);
      RegDeleteKeyIncludingSubkeys(HKLM, Listed);
    end else if OldVersion <> '' then
      RegWriteStringValue(HKLM, Listed, 'DisplayVersion', OldVersion);
  end;
end;

{ ---- removing ---- }

var
  DropData: Boolean;

function InitializeUninstall: Boolean;
var
  Form: TSetupForm;
  Text: TNewStaticText;
  Box: TNewCheckBox;
  Go, Stop: TNewButton;
begin
  Result := True;
  if not RegQueryStringValue(HKLM, Key, 'DataDir', DataDir) then DataDir := '';
  DropData := Param('DELETEDATA', '0') = '1';
  if UninstallSilent or (DataDir = '') then exit;
#if Ver >= 0x06050000
  Form := CreateCustomForm(ScaleX(440), ScaleY(190), False, False);
#else
  Form := CreateCustomForm;
  Form.ClientWidth := ScaleX(440);
  Form.ClientHeight := ScaleY(190);
#endif
  try
    Form.Caption := 'Remove the GHMS hotel system';
    Text := TNewStaticText.Create(Form);
    Text.Parent := Form;
    Text.SetBounds(ScaleX(20), ScaleY(20), ScaleX(400), ScaleY(60));
    Text.AutoSize := False;
    Text.WordWrap := True;
    Text.Caption := 'The program is removed. Your hotel''s rooms, bookings, bills and staff logins stay on this computer, and are used again if you install GHMS again.';
    Box := TNewCheckBox.Create(Form);
    Box.Parent := Form;
    Box.SetBounds(ScaleX(20), ScaleY(90), ScaleX(400), ScaleY(24));
    Box.Caption := 'Also delete all of the hotel''s records from this computer';
    Go := TNewButton.Create(Form);
    Go.Parent := Form;
    Go.SetBounds(ScaleX(250), ScaleY(145), ScaleX(80), ScaleY(28));
    Go.Caption := 'Next';
    Go.ModalResult := mrOk;
    Stop := TNewButton.Create(Form);
    Stop.Parent := Form;
    Stop.SetBounds(ScaleX(340), ScaleY(145), ScaleX(80), ScaleY(28));
    Stop.Caption := 'Cancel';
    Stop.ModalResult := mrCancel;
    Stop.Cancel := True;
    Form.ActiveControl := Stop;
    Result := Form.ShowModal = mrOk;
    DropData := Box.Checked;
  finally
    Form.Free;
  end;
  if Result and DropData then
    Result := MsgBox('Delete ALL of the hotel''s records on this computer: every booking, bill, guest and staff login, and the backups made here?' + #13#10#13#10 +
      DataDir + #13#10#13#10 + 'This can''t be undone.', mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES;
end;

procedure CurUninstallStepChanged(Step: TUninstallStep);
var
  N: Integer;
  App: String;
begin
  App := ExpandConstant('{app}');
  if Step = usUninstall then begin
    if not StopService then RaiseException('The hotel system could not be stopped. Restart the computer and try again.');
    if not Exec(App + '\hms-service.exe', 'uninstall', App, SW_HIDE, ewWaitUntilTerminated, N) or (N <> 0) then
      Tool('sc.exe', 'delete ' + Service);
    CloseFirewall;
    SleepAgain;
  end;
  if (Step = usPostUninstall) then begin
    RegDeleteValue(HKLM, Key, 'Build');
    RegDeleteValue(HKLM, Key, 'Shortcut');
    if DropData and (DataDir <> '') and FileExists(DataDir + '\hotel.db') then begin
      DelTree(DataDir, True, True, True);
      DelTree(Root, True, True, True);
      RegDeleteKeyIncludingSubkeys(HKLM, Key);
    end;
  end;
end;
