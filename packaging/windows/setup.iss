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
[Icons]
Name: "{userprograms}\Octact"; Filename: "{app}\Octact.exe"; WorkingDir: "{app}"
#endif

[Code]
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
