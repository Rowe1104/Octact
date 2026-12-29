; Compile only through packaging/release/build_installers.py.
[Setup]
AppId=Octact.{#Edition}.{#CPU}
AppName={#Title}
AppVersion={#Tag}
AppPublisher=Octact
SetupIconFile={#SetupIcon}
VersionInfoVersion={#Numeric}
VersionInfoDescription={#Binding}
DefaultDirName={localappdata}\Programs\{#Title}
PrivilegesRequired=lowest
ArchitecturesAllowed={#Allowed}
ArchitecturesInstallIn64BitMode={#Allowed}
DisableProgramGroupPage=yes
DisableDirPage=no
UsePreviousAppDir=yes
UninstallFilesDir={app}\resources\uninstall
UninstallDisplayIcon={app}\{#Icon}
UninstallDisplayName={#Title} ({#CPU})
#if Edition == "desktop"
CloseApplications=yes
CloseApplicationsFilter=*.exe,*.dll
#else
CloseApplications=no
#endif
RestartApplications=no
WizardStyle=modern
Compression=none
SolidCompression=yes
MergeDuplicateFiles=no
OutputDir={#Output}
OutputBaseFilename={#Base}

[Files]
#include "payload.iss"

#if Edition == "desktop"
[UninstallDelete]
Type: files; Name: "{userdesktop}\Octact.lnk"

[Icons]
Name: "{userprograms}\Octact"; Filename: "{app}\Octact.exe"; WorkingDir: "{app}"
#endif

[Code]
#if Edition == "desktop"
var
  OpenOctact, AddShortcut: TNewCheckBox;

function FinishOption(Caption: String): TNewCheckBox;
begin
  Result := TNewCheckBox.Create(WizardForm);
  Result.Parent := WizardForm.FinishedPage;
  Result.Left := WizardForm.FinishedLabel.Left;
  Result.Width := WizardForm.FinishedLabel.Width;
  Result.Height := ScaleY(22);
  Result.Caption := Caption;
  Result.Checked := True;
end;

procedure InitializeWizard;
begin
  if WizardSilent then exit;
  OpenOctact := FinishOption('打开 Octact');
  AddShortcut := FinishOption('添加桌面快捷方式');
end;

procedure CurPageChanged(CurPageID: Integer);
begin
  if (CurPageID <> wpFinished) or WizardSilent then exit;
  OpenOctact.Top := WizardForm.FinishedLabel.Top +
    WizardForm.FinishedLabel.Height + ScaleY(12);
  AddShortcut.Top := OpenOctact.Top + OpenOctact.Height + ScaleY(4);
end;

// ExecAsOriginalUser cannot drop elevation when Setup itself was started
// with Run as administrator. In this case only use a non-elevated shell.
type
  TStartup = record
    Size: Cardinal;
    Reserved: array[0..15] of Cardinal;
  end;
  TProcessInfo = record
    ProcessHandle, ThreadHandle, ProcessId, ThreadId: Cardinal;
  end;

function GetShellWindow: HWND;
  external 'GetShellWindow@user32.dll stdcall';
function ShellPID(Window: HWND; var PID: Cardinal): Cardinal;
  external 'GetWindowThreadProcessId@user32.dll stdcall';
function OpenProcess(Access: Cardinal; Inherit: Boolean; PID: Cardinal): Cardinal;
  external 'OpenProcess@kernel32.dll stdcall';
function OpenProcessToken(Process, Access: Cardinal; var Token: Cardinal): Boolean;
  external 'OpenProcessToken@advapi32.dll stdcall';
function TokenInfo(Token, InfoClass: Cardinal; var Value: Cardinal;
  Size: Cardinal; var Returned: Cardinal): Boolean;
  external 'GetTokenInformation@advapi32.dll stdcall';
function LaunchAsUser(Token, Flags: Cardinal; App: String; Cmd, CreationFlags,
  Environment: Cardinal; Dir: String; var Startup: TStartup; var Info: TProcessInfo): Boolean;
  external 'CreateProcessWithTokenW@advapi32.dll stdcall';
function ReleaseHandle(Handle: Cardinal): Boolean;
  external 'CloseHandle@kernel32.dll stdcall';

function StartOctact(App, Dir: String): Boolean;
var
  Code: Integer;
  PID, ProcessHandle, Token, Elevated, Returned: Cardinal;
  Startup: TStartup;
  Info: TProcessInfo;
begin
  if not IsAdmin then
  begin
    Result := ExecAsOriginalUser(App, '', Dir, SW_SHOWNORMAL, ewNoWait, Code);
    exit;
  end;
  Result := False;
  if ShellPID(GetShellWindow, PID) = 0 then exit;
  ProcessHandle := OpenProcess($1000, False, PID);
  if ProcessHandle = 0 then exit;
  try
    // TOKEN_QUERY | TOKEN_DUPLICATE | TOKEN_ASSIGN_PRIMARY
    if not OpenProcessToken(ProcessHandle, $000B, Token) then exit;
    try
      if not TokenInfo(Token, 20, Elevated, 4, Returned) then exit;
      if (Returned <> 4) or (Elevated <> 0) then exit;
      Startup.Size := 68; // STARTUPINFOW for the 32-bit Inno 6 setup process
      Result := LaunchAsUser(Token, 0, App, 0, 0, 0, Dir, Startup, Info);
      if Result then
      begin
        ReleaseHandle(Info.ThreadHandle);
        ReleaseHandle(Info.ProcessHandle);
      end;
    finally
      ReleaseHandle(Token);
    end;
  finally
    ReleaseHandle(ProcessHandle);
  end;
end;

procedure FinishError(Message: String);
begin
  Log(Message);
  if not WizardSilent then MsgBox(Message, mbError, MB_OK);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  App, Dir: String;
  Launch: Boolean;
begin
  if CurStep <> ssDone then exit;
  App := ExpandConstant('{app}\Octact.exe');
  Dir := ExpandConstant('{app}');
  if WizardSilent then
    Launch := ExpandConstant('{param:OCTACT_RELAUNCH|0}') = '1'
  else
  begin
    Launch := OpenOctact.Checked;
    if AddShortcut.Checked then
    try
      CreateShellLink(ExpandConstant('{userdesktop}\Octact.lnk'),
        'Octact', App, '', Dir, App, 0, SW_SHOWNORMAL);
    except
      FinishError('未能创建 Octact 桌面快捷方式。');
    end;
  end;
  if Launch then
  try
    if not StartOctact(App, Dir) then
      FinishError('无法以普通用户身份启动 Octact，请从开始菜单打开。');
  except
    FinishError('启动 Octact 失败，请从开始菜单打开。');
  end;
end;
#endif

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Prev, Dir: String;
  Find: TFindRec;
begin
  Dir := ExpandConstant('{app}');
  Result := 'Please choose an empty folder. Do not mix installations.';
  if RegQueryStringValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\Octact.{#Edition}.{#CPU}_is1',
                         'Inno Setup: App Path', Prev) then
  begin
    if (CompareText(Prev, Dir) = 0) and FileExists(Dir + '\resources\metadata\INSTALL.json') then
      Result := ''
    else
      Result := 'Reinstall in the original location or uninstall the previous copy first.';
    exit;
  end;
#if Edition == "desktop"
  if FileExists(ExpandConstant('{userprograms}\Octact.lnk')) then
  begin
    Result := 'An existing Octact shortcut was found. Move it before installing.';
    exit;
  end;
#endif
  if DirExists(Dir) and FindFirst(Dir + '\*', Find) then
  try
    repeat
      if (Find.Name <> '.') and (Find.Name <> '..') then exit;
    until not FindNext(Find);
  finally
    FindClose(Find);
  end;
  Result := '';
end;
