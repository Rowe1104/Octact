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
CloseApplications=no
; Older desktops explicitly pass /CLOSEAPPLICATIONS. Never register payloads
; with Restart Manager even when that switch overrides CloseApplications.
CloseApplicationsFilter=*.octact-no-close
SetupMutex=Octact.Setup.{#Edition}.{#CPU}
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
zhcn.WizardInstalling=正在安装
zhcn.InstallingLabel=正在安装 [name]，请稍候。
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
en.StageFailed=Could not stage or verify Octact. Check free space, folder access and the installer checksum, then retry.
zhcn.StageFailed=无法写入或验证新版本。请检查剩余空间、目录权限及安装包校验值后重试。
en.Busy=Octact could not replace its files. After tasks finish, exit Octact and all clients using its CLI or MCP, then run Setup again in the same folder.
zhcn.Busy=无法替换 Octact 文件。请等待任务完成，退出 Octact 和所有使用其 CLI 或 MCP 的客户端，再在原目录运行安装程序。
en.Recovery=Update incomplete. Keep any .octact-pending folder. Check resources\update.log and retry with the same verified installer.
zhcn.Recovery=更新未完成。请保留已有的 .octact-pending 目录，检查 resources\update.log，使用同一已校验安装包重试。

[Files]
Source: "payload.bin"; Flags: dontcopy
Source: "setup-agent.exe"; Flags: dontcopy
#if Edition == "desktop"
Source: "setup-gui.exe"; Flags: dontcopy
#endif
Source: "{tmp}\setup-agent.exe"; DestDir: "{app}"; DestName: "octact-cli.exe"; Flags: external ignoreversion; Check: ReplaceEntries
#if Edition == "desktop"
Source: "{tmp}\setup-gui.exe"; DestDir: "{app}"; DestName: "Octact.exe"; Flags: external ignoreversion; Check: ReplaceEntries
#endif

Source: "{tmp}\setup-agent.exe"; DestDir: "{app}\resources\uninstall"; DestName: "agent-{#AgentHash}.exe"; Flags: external onlyifdoesntexist

[Dirs]
Name: "{app}"; Flags: uninsalwaysuninstall
Name: "{app}\resources"; Flags: uninsalwaysuninstall
Name: "{app}\resources\uninstall"; Flags: uninsalwaysuninstall

[UninstallDelete]
Type: files; Name: "{app}\resources\switch.lock"
Type: dirifempty; Name: "{app}\resources\versions"

#if Edition == "desktop"
Type: files; Name: "{userdesktop}\Octact.lnk"

[Icons]
Name: "{userprograms}\Octact"; Filename: "{app}\Octact.exe"; WorkingDir: "{app}"; Check: NeedStartShortcut
#endif

[Code]
var
  Targets: TStringList;
  Pending, Retired: String;
  RecoveryRequired, Maintenance, Staged, Managed, ResumeStage, RecoverEntries: Boolean;
  PreviousTag: String;
  AgentStaged, PublishedWithError: Boolean;

function ReplaceEntries: Boolean;
begin
  Result := Maintenance;
end;

function RunAgent(Operation: String): Boolean;
var
  Code: Integer;
  Agent, Args: String;
begin
  Agent := ExpandConstant('{tmp}\setup-agent.exe');
  Args := Operation + ' "' + ExpandConstant('{app}') + '" {#PackHash}';
  Result := (GetSHA256OfFile(Agent) = '{#AgentHash}') and
    Exec(Agent, Args, ExpandConstant('{tmp}'), SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
  Log('Octact ' + Operation + ' exit ' + IntToStr(Code));
  if (Operation = 'commit') and (Code = 11) then
  begin
    PublishedWithError := True;
    Result := True;
  end;
end;


function OpenForWrite(Path: String; Access, Share, Security, Creation,
  Flags, Template: Cardinal): Integer;
  external 'CreateFileW@kernel32.dll stdcall';
function ReleaseHandle(Handle: Cardinal): Boolean;
  external 'CloseHandle@kernel32.dll stdcall';
function TimedMessage(Window: HWND; Text, Caption: String; Flags,
  Language, Timeout: Cardinal): Integer;
  external 'MessageBoxTimeoutW@user32.dll stdcall delayload';

function Writable(Path: String): Boolean;
var
  Handle: Integer;
begin
  // GENERIC_WRITE, OPEN_EXISTING. A mapped desktop DLL or OCR image is busy.
  Handle := OpenForWrite(Path, $40000000, 7, 0, 3, 0, 0);
  Result := Handle <> -1;
  if Result then ReleaseHandle(Handle);
end;

function FinishUpgrade(Commit: Boolean): Boolean;
var
  I: Integer;
  Saved, Dest: String;
begin
  Result := True;
  if Pending = '' then exit;
  for I := Targets.Count - 1 downto 0 do
  begin
    Saved := Pending + '\' + IntToStr(I);
    if not FileExists(Saved) then continue;
    Dest := ExpandConstant('{app}\') + Targets[I];
    if not Commit then
    begin
      // Never replace a file created by another process during rollback.
      if FileExists(Dest) and
         (((Targets[I] = 'octact-cli.exe') and (GetSHA256OfFile(Dest) = '{#AgentHash}')) or
          ((Targets[I] = 'Octact.exe') and (GetSHA256OfFile(Dest) = '{#GuiHash}'))) then
        DeleteFile(Dest);
      if not RenameFile(Saved, Dest) then Result := False;
    end
    else if not DeleteFile(Saved) then
    begin
      // A running MCP still maps the old image. The next CLI startup can
      // remove this exact file once Windows releases the last mapping.
      if (Targets[I] <> 'octact-cli.exe') or not RenameFile(Saved, Retired) then
        Result := False;
    end;
  end;
  if Result then
  begin
    DeleteFile(Pending + '\targets.txt');
    Result := RemoveDir(Pending);
    if Result then DeleteFile(ExpandConstant('{app}\resources\entries.dat'));
  end;
  Pending := '';
  RecoveryRequired := not Result;
end;

function ReserveUpgrade(Dir: String): String;
var
  I, Retries: Integer;
  Path, Guard: String;
begin
  Result := CustomMessage('Busy');
  Guard := Dir + '\.octact-pending';
  // v0.4 and later already reject new CLI and desktop sessions while
  // this guard exists. Never adopt a pre-existing transaction.
  if not RunAgent('journal') then exit;
  if not CreateDir(Guard) then exit;
  Pending := Guard;
  // Keep the zero-based backup index readable after an external interruption.
  Targets.SaveToFile(Guard + '\targets.txt');
  Retries := 50;
  for I := 0 to Targets.Count - 1 do
  begin
    Path := Dir + '\' + Targets[I];
    if DirExists(Path) then exit;
    if not FileExists(Path) then continue;
    // Permit the original desktop to release WebView on a normal exit.
    // The CLI alone may remain mapped. Renaming it is the actual test of
    // delete sharing, even for a process started during this check.
    if (Targets[I] = 'octact-cli.exe') and not Managed then
    begin
      Retired := Path + '.' + GetSHA256OfFile(Path) + '.old';
      if FileExists(Retired) or DirExists(Retired) then exit;
    end
    else
      while not Writable(Path) do
      begin
        if Retries = 0 then exit;
        Retries := Retries - 1;
        Sleep(100);
      end;
  end;
  for I := 0 to Targets.Count - 1 do
  begin
    Path := Dir + '\' + Targets[I];
    if FileExists(Path) and not RenameFile(Path, Guard + '\' + IntToStr(I)) then exit;
  end;
  Result := '';
end;

procedure ReportFailure(Message: String);
begin
  Log(Message);
#if Edition == "desktop"
  // /SUPPRESSMSGBOXES hides PrepareToInstall errors on automatic updates.
  if WizardSilent and (ExpandConstant('{param:OCTACT_RELAUNCH|0}') = '1') then
    TimedMessage(0, Message, 'Octact', $10, 0, 10000);
#endif
  if RecoveryRequired and not WizardSilent then
    MsgBox(Message, mbError, MB_OK);
end;

function GetCustomSetupExitCode: Integer;
begin
  Result := 0;
  if RecoveryRequired then Result := 10;
end;

procedure DeinitializeSetup;
begin
  if Pending <> '' then
  begin
    if FinishUpgrade(False) then ReportFailure(CustomMessage('Busy'))
    else ReportFailure(CustomMessage('Recovery'));
  end;
  if AgentStaged then RunAgent('abort');
  if Targets <> nil then Targets.Free;
end;

<event('CurStepChanged')>
procedure CommitUpgrade(CurStep: TSetupStep);
begin
  if (CurStep <> ssPostInstall) or not Staged then exit;
  if RunAgent('commit') then
  begin
    AgentStaged := False;
    if not FinishUpgrade(True) or PublishedWithError then
    begin
      RecoveryRequired := True;
      ReportFailure(CustomMessage('Recovery'));
    end;
  end
  else
  begin
    if PreviousTag <> '' then
      RegWriteStringValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\Octact.{#Edition}.{#CPU}_is1',
        'DisplayVersion', PreviousTag);
    RecoveryRequired := True;
    ReportFailure(CustomMessage('Recovery'));
  end;
end;

#if Edition == "desktop"
var
  OpenOctact, AddShortcut: TNewCheckBox;

function NeedStartShortcut: Boolean;
begin
  // Rollback removes links written by Setup, including overwritten links.
  // The launcher path is unchanged on an in-place upgrade.
  Result := not FileExists(ExpandConstant('{userprograms}\Octact.lnk'));
end;

procedure RemoveLoginStartup;
var
  Key, Command: String;
begin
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
function LaunchAsUser(Token, Flags: Cardinal; App, Cmd: String; CreationFlags,
  Environment: Cardinal; Dir: String; var Startup: TStartup; var Info: TProcessInfo): Boolean;
  external 'CreateProcessWithTokenW@advapi32.dll stdcall';
function WaitParent(Handle, Milliseconds: Cardinal): Cardinal;
  external 'WaitForSingleObject@kernel32.dll stdcall';

function StartOctact(App, Dir: String): Boolean;
var
  Code: Integer;
  PID, ProcessHandle, Token, Elevated, Returned: Cardinal;
  Startup: TStartup;
  Info: TProcessInfo;
  Params, Instance, Command: String;
begin
  Params := '';
  if WizardSilent then
  begin
    PID := StrToIntDef(ExpandConstant('{param:OCTACT_PARENT|0}'), 0);
    if PID <> 0 then
    begin
      ProcessHandle := OpenProcess($100000, False, PID);
      if ProcessHandle <> 0 then
      try
        if WaitParent(ProcessHandle, 15000) <> 0 then
        begin
          Result := False;
          exit;
        end;
      finally
        ReleaseHandle(ProcessHandle);
      end;
    end;
    Instance := ExpandConstant('{param:OCTACT_INSTANCE|}');
    if Instance <> '' then
    begin
      if Pos('"', Instance) > 0 then
      begin
        Result := False;
        exit;
      end;
      Params := '--instance-dir "' + Instance + '"';
    end;
  end;
  if not IsAdmin then
  begin
    Result := ExecAsOriginalUser(App, Params, Dir, SW_SHOWNORMAL, ewNoWait, Code);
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
      Command := '"' + App + '" ' + Params;
      Result := LaunchAsUser(Token, 0, App, Command, 0, 0, Dir, Startup, Info);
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
  if WizardSilent then TimedMessage(0, Message, 'Octact', $10, 0, 10000)
  else MsgBox(Message, mbError, MB_OK);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  App, Dir: String;
  Launch: Boolean;
begin
  if CurStep <> ssDone then exit;
  if RecoveryRequired then exit;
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
    begin
      RecoveryRequired := True;
      FinishError(CustomMessage('LaunchDenied'));
    end;
  except
    RecoveryRequired := True;
    FinishError(CustomMessage('LaunchFailed'));
  end;
end;
#endif

function EmptyResourceDir(Dir: String): Boolean;
var
  Find: TFindRec;
begin
  Result := False;
  if not DirExists(Dir) then exit;
  if FindFirst(Dir + '\*', Find) then
  try
    repeat
      if (Find.Name <> '.') and (Find.Name <> '..') then exit;
    until not FindNext(Find);
  finally
    FindClose(Find);
  end;
  Result := True;
end;

function CheckLocation(Dir: String): String;
var
  Prev, Key: String;
  Find: TFindRec;
begin
  Key := 'Software\Microsoft\Windows\CurrentVersion\Uninstall\Octact.{#Edition}.{#CPU}_is1';
  Maintenance := True;
  Managed := False;
  ResumeStage := False;
  RecoverEntries := False;
  PreviousTag := '';
  Result := CustomMessage('EmptyFolder');
  if RegQueryStringValue(HKCU, Key, 'Inno Setup: App Path', Prev) then
  begin
    Result := CustomMessage('PreviousLocation');
    if CompareText(Prev, Dir) <> 0 then exit;
    RegQueryStringValue(HKCU, Key, 'DisplayVersion', PreviousTag);
    Result := CustomMessage('Recovery');
    if FileExists(Dir + '\.octact-pending') then exit;
    if DirExists(Dir + '\.octact-pending') then
    begin
      if not FileExists(Dir + '\resources\entries.dat') then exit;
      RecoverEntries := True;
    end;
    if FileExists(Dir + '\resources\current.dat') or FileExists(Dir + '\resources\good.dat') then
    begin
      Managed := True;
      Maintenance := ExpandConstant('{param:OCTACT_MAINTAIN|0}') = '1';
      if not RecoverEntries and not Maintenance and not FileExists(Dir + '\octact-cli.exe') then exit;
#if Edition == "desktop"
      if not RecoverEntries and not Maintenance and not FileExists(Dir + '\Octact.exe') then exit;
#endif
    end
    else if not FileExists(Dir + '\resources\metadata\INSTALL.json') and
            not FileExists(Dir + '\resources\pending.dat') then
    begin
      // A fresh install may stop after registration and before selection.
      if not FileExists(Dir + '\resources\staged.dat') then exit;
      ResumeStage := True;
    end;
    Result := '';
    exit;
  end;
#if Edition == "desktop"
  if FileExists(ExpandConstant('{userprograms}\Octact.lnk')) and not FileExists(Dir + '\resources\staged.dat') then
  begin
    Result := CustomMessage('ExistingShortcut');
    exit;
  end;
#endif
  if FileExists(Dir + '\resources\staged.dat') and FileExists(Dir + '\resources\switch.lock') then
  begin
    ResumeStage := True;
    Result := '';
    exit;
  end;
  if DirExists(Dir) and FindFirst(Dir + '\*', Find) then
  try
    repeat
      if (Find.Name <> '.') and (Find.Name <> '..') and
         not ((Find.Name = 'resources') and EmptyResourceDir(Dir + '\resources')) then exit;
    until not FindNext(Find);
  finally
    FindClose(Find);
  end;
  Result := '';
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Dir: String;
begin
  Dir := ExpandConstant('{app}');
  Result := CheckLocation(Dir);
  if Result = '' then
  try
    if not FileExists(ExpandConstant('{tmp}\payload.bin')) then
    begin
      ExtractTemporaryFile('payload.bin');
      ExtractTemporaryFile('setup-agent.exe');
#if Edition == "desktop"
      ExtractTemporaryFile('setup-gui.exe');
#endif
    end;
    if RecoverEntries and not RunAgent('recover') then Result := CustomMessage('Recovery')
    else if ResumeStage and not RunAgent('resume') then Result := CustomMessage('Recovery')
    else
    begin
      AgentStaged := RunAgent('stage');
      if not AgentStaged then Result := CustomMessage('StageFailed');
    end;
    if AgentStaged and Maintenance and (PreviousTag <> '') then
    begin
      if Targets = nil then
      begin
        Targets := TStringList.Create;
        Targets.Add('octact-cli.exe');
#if Edition == "desktop"
        Targets.Add('Octact.exe');
#endif
      end;
      Result := ReserveUpgrade(Dir);
    end;
  except
    Result := CustomMessage('Busy');
  end;
  Staged := Result = '';
  if not Staged then
  begin
    if not FinishUpgrade(False) then Result := CustomMessage('Recovery');
    if AgentStaged then RunAgent('abort');
    AgentStaged := False;
    ReportFailure(Result);
  end;
end;

procedure CurUninstallStepChanged(Step: TUninstallStep);
var
  Agent, Dir: String;
  Code: Integer;
begin
  if Step <> usUninstall then exit;
  if CheckForMutexes('Octact.Setup.{#Edition}.{#CPU}') then Abort;
  CreateMutex('Octact.Setup.{#Edition}.{#CPU}');
  Dir := ExpandConstant('{app}');
  Agent := ExpandConstant('{tmp}\setup-agent.exe');
  if not FileCopy(Dir + '\resources\uninstall\agent-{#AgentHash}.exe', Agent, True) or
     (GetSHA256OfFile(Agent) <> '{#AgentHash}') or
     not Exec(Agent, 'uninstall "' + Dir + '"', ExpandConstant('{tmp}'), SW_HIDE, ewWaitUntilTerminated, Code)
     or (Code <> 0) then
  begin
    Log(CustomMessage('Busy'));
    SuppressibleMsgBox(CustomMessage('Busy'), mbError, MB_OK, IDOK);
    Abort;
  end;
#if Edition == "desktop"
  RemoveLoginStartup;
#endif
end;
