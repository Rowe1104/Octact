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
LanguageDetectionMethod=uilanguage
ShowLanguageDialog=auto
Compression=none
SolidCompression=yes
MergeDuplicateFiles=no
OutputDir={#Output}
OutputBaseFilename={#Base}

[Languages]
Name: "en"; MessagesFile: "compiler:Default.isl"
Name: "zhcn"; MessagesFile: "compiler:Default.isl"

; The pinned Inno installer ships no Simplified Chinese translation.
[LangOptions]
zhcn.LanguageName=简体中文
zhcn.LanguageID=$0804
zhcn.LanguageCodePage=936

[Messages]
zhcn.SetupAppTitle=安装程序
zhcn.SetupWindowTitle=安装 %1
zhcn.UninstallAppTitle=卸载程序
zhcn.UninstallAppFullTitle=卸载 %1
zhcn.ConfirmTitle=确认
zhcn.ErrorTitle=错误
zhcn.SelectLanguageTitle=选择安装语言
zhcn.SelectLanguageLabel=请选择安装期间使用的语言。
zhcn.ButtonBack=< 上一步(&B)
zhcn.ButtonNext=下一步(&N) >
zhcn.ButtonInstall=安装(&I)
zhcn.ButtonOK=确定
zhcn.ButtonCancel=取消
zhcn.ButtonYes=是(&Y)
zhcn.ButtonNo=否(&N)
zhcn.ButtonFinish=完成(&F)
zhcn.ButtonBrowse=浏览(&B)...
zhcn.ButtonWizardBrowse=浏览(&R)...
zhcn.ButtonNewFolder=新建文件夹(&M)
zhcn.WelcomeLabel1=欢迎使用 [name] 安装向导
zhcn.WelcomeLabel2=将在这台电脑上安装 [name/ver]。请先保存工作并关闭其他应用。
zhcn.ClickNext=点击“下一步”继续，或点击“取消”退出安装。
zhcn.WizardSelectDir=选择安装位置
zhcn.SelectDirDesc=要将 [name] 安装到哪里？
zhcn.SelectDirLabel3=[name] 将安装到以下文件夹。
zhcn.SelectDirBrowseLabel=点击“下一步”继续，或点击“浏览”选择其他文件夹。
zhcn.DiskSpaceGBLabel=至少需要 [gb] GB 可用空间。
zhcn.DiskSpaceMBLabel=至少需要 [mb] MB 可用空间。
zhcn.BrowseDialogTitle=浏览文件夹
zhcn.BrowseDialogLabel=请选择文件夹，然后点击“确定”。
zhcn.DirExistsTitle=文件夹已存在
zhcn.DirExists=文件夹已存在。%n%n%1%n%n仍要安装到此处吗？
zhcn.DirDoesntExistTitle=文件夹不存在
zhcn.DirDoesntExist=要创建以下文件夹吗？%n%n%1
zhcn.InvalidDirName=文件夹名称无效。
zhcn.DirNameTooLong=文件夹名称或路径过长。
zhcn.InvalidDrive=所选驱动器或共享位置无法访问，请重新选择。
zhcn.ErrorCreatingDir=无法创建文件夹“%1”
zhcn.WizardReady=准备安装
zhcn.ReadyLabel1=即将在这台电脑上安装 [name]。
zhcn.ReadyLabel2a=点击“安装”继续，或点击“上一步”修改设置。
zhcn.ReadyLabel2b=点击“安装”继续。
zhcn.ReadyMemoDir=安装位置
zhcn.WizardPreparing=正在准备安装
zhcn.PreparingDesc=正在准备安装 [name]。
zhcn.CannotContinue=安装无法继续，请点击“取消”退出。
zhcn.ApplicationsFound=以下应用正在使用需要更新的文件。请保存工作，建议允许安装程序自动关闭这些应用。
zhcn.CloseApplications=自动关闭这些应用(&A)
zhcn.DontCloseApplications=保持这些应用运行(&D)
zhcn.WizardInstalling=正在安装
zhcn.InstallingLabel=正在安装 [name]，请稍候。
zhcn.StatusClosingApplications=正在关闭应用...
zhcn.StatusCreateDirs=正在创建文件夹...
zhcn.StatusExtractFiles=正在解压文件...
zhcn.StatusCreateIcons=正在创建快捷方式...
zhcn.StatusCreateRegistryEntries=正在写入注册表...
zhcn.StatusSavingUninstall=正在保存卸载信息...
zhcn.StatusRunProgram=即将完成安装...
zhcn.StatusRollback=正在撤销更改...
zhcn.FinishedHeadingLabel=[name] 安装完成
zhcn.FinishedLabelNoIcons=[name] 已安装到这台电脑上。
zhcn.FinishedLabel=[name] 已安装，可从开始菜单打开。
zhcn.ClickFinish=点击“完成”退出安装向导。
zhcn.FinishedRestartLabel=需要重启电脑才能完成 [name] 安装。现在重启吗？
zhcn.FinishedRestartMessage=需要重启电脑才能完成 [name] 安装。现在重启吗？
zhcn.YesRadio=现在重启(&Y)
zhcn.NoRadio=稍后手动重启(&N)
zhcn.ExitSetupTitle=退出安装
zhcn.ExitSetupMessage=安装尚未完成。确定要退出吗？
zhcn.SetupAborted=安装未完成。请解决问题后重新运行安装程序。
zhcn.ConfirmUninstall=确定要移除 %1 及其所有组件吗？
zhcn.WizardUninstalling=卸载进度
zhcn.StatusUninstalling=正在卸载 %1...
zhcn.UninstallStatusLabel=正在移除 %1，请稍候。
zhcn.UninstalledAll=已成功卸载 %1。
zhcn.UninstalledMost=已卸载 %1。部分文件需要手动移除。
zhcn.UninstalledAndNeedsRestart=需要重启电脑才能完成 %1 卸载。现在重启吗？

[CustomMessages]
en.RemoveStartupFailed=Could not remove Octact from login startup.
zhcn.RemoveStartupFailed=无法移除 Octact 登录自启动项。
en.Launch=Launch Octact
zhcn.Launch=启动 Octact
en.Shortcut=Create a desktop shortcut
zhcn.Shortcut=创建桌面快捷方式
en.ShortcutFailed=Could not create the Octact desktop shortcut.
zhcn.ShortcutFailed=未能创建 Octact 桌面快捷方式。
en.LaunchDenied=Could not start Octact as a standard user. Open it from the Start menu.
zhcn.LaunchDenied=无法以普通用户身份启动 Octact，请从开始菜单打开。
en.LaunchFailed=Could not start Octact. Open it from the Start menu.
zhcn.LaunchFailed=启动 Octact 失败，请从开始菜单打开。
en.EmptyFolder=Choose an empty folder to keep installations separate.
zhcn.EmptyFolder=请选择空文件夹，避免混用不同版本。
en.PreviousLocation=Reinstall in the original location or uninstall the previous copy first.
zhcn.PreviousLocation=请在原目录重新安装，或先卸载旧版。
en.ExistingShortcut=Move the existing Octact shortcut before installing.
zhcn.ExistingShortcut=请先移走开始菜单中已有的 Octact 快捷方式。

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

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Key, Command: String;
begin
  if CurUninstallStep <> usUninstall then exit;
  Key := 'Software\Microsoft\Windows\CurrentVersion\Run';
  if RegQueryStringValue(HKCU, Key, 'Octact', Command) and
     (CompareText(Command, '"' + ExpandConstant('{app}\Octact.exe') + '" --autostart') = 0) then
    if not RegDeleteValue(HKCU, Key, 'Octact') then
      RaiseException(CustomMessage('RemoveStartupFailed'));
end;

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
  OpenOctact := FinishOption(CustomMessage('Launch'));
  AddShortcut := FinishOption(CustomMessage('Shortcut'));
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
      FinishError(CustomMessage('ShortcutFailed'));
    end;
  end;
  if Launch then
  try
    if not StartOctact(App, Dir) then
      FinishError(CustomMessage('LaunchDenied'));
  except
    FinishError(CustomMessage('LaunchFailed'));
  end;
end;
#endif

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Prev, Dir: String;
  Find: TFindRec;
begin
  Dir := ExpandConstant('{app}');
  Result := CustomMessage('EmptyFolder');
  if RegQueryStringValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\Octact.{#Edition}.{#CPU}_is1',
                         'Inno Setup: App Path', Prev) then
  begin
    if (CompareText(Prev, Dir) = 0) and FileExists(Dir + '\resources\metadata\INSTALL.json') then
      Result := ''
    else
      Result := CustomMessage('PreviousLocation');
    exit;
  end;
#if Edition == "desktop"
  if FileExists(ExpandConstant('{userprograms}\Octact.lnk')) then
  begin
    Result := CustomMessage('ExistingShortcut');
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
