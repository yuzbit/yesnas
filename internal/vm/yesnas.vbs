' YesNAS shared folders: after login, shows the shared folders on the NAS as drives. The list is on the YesNAS disc and is updated by the NAS.
Option Explicit
On Error Resume Next
Dim fso, sh, net, home, me_, lock, box, n
Set fso = CreateObject("Scripting.FileSystemObject")
Set sh = CreateObject("WScript.Shell")
Set net = CreateObject("WScript.Network")
home = sh.ExpandEnvironmentStrings("%LOCALAPPDATA%") & "\YesNAS"
me_ = home & "\YesNAS.vbs"

If LCase(WScript.ScriptFullName) <> LCase(me_) Then
  If Not fso.FolderExists(home) Then fso.CreateFolder home
  If fso.FileExists(me_) Then fso.GetFile(me_).Attributes = 0
  StopOld
  Err.Clear
  fso.CopyFile WScript.ScriptFullName, me_, True
  fso.GetFile(me_).Attributes = 0
  sh.RegWrite "HKCU\Software\Microsoft\Windows\CurrentVersion\Run\YesNAS", "wscript.exe """ & me_ & """", "REG_SZ"
  If Err.Number <> 0 Then
    MsgBox "Installation failed: " & Err.Description, 48, "YesNAS"
  Else
    Memory
    sh.Run "wscript.exe """ & me_ & """"
    If WScript.Arguments.Count = 0 Then MsgBox "Installed. The shared folders will appear in This PC and connect automatically at each login.", 64, "YesNAS"
  End If
  WScript.Quit
End If

' Only one runs at a time; when switching to a new version, wait for the old one to exit
WScript.Sleep 500
Set lock = fso.OpenTextFile(home & "\lock", 2, True)
If Err.Number <> 0 Then WScript.Quit

box = ""
n = 0
Do
  Err.Clear
  If n Mod 10 = 0 Then Update
  n = n + 1
  If box <> "" Then Receive
  WScript.Sleep 1000
Loop

' The memory driver lets Windows tell the NAS how much memory it really uses. Installed once from the disc, which asks for administrator rights.
Sub Memory()
  Dim msi, x
  On Error Resume Next
  msi = fso.BuildPath(fso.GetParentFolderName(WScript.ScriptFullName), "VIRTIO.MSI")
  If Not fso.FileExists(msi) Then Exit Sub
  For Each x In GetObject("winmgmts:").ExecQuery("select Name from Win32_Service where Name='BalloonService'")
    Exit Sub
  Next
  CreateObject("Shell.Application").ShellExecute "msiexec.exe", "/i """ & msi & """ /qn /norestart ADDLOCAL=FE_balloon_driver", "", "runas", 0
End Sub

' End the old version that is running
Sub StopOld()
  Dim p
  On Error Resume Next
  For Each p In GetObject("winmgmts:").ExecQuery("select * from Win32_Process where Name='wscript.exe'")
    If InStr(1, p.CommandLine & "", me_, 1) > 0 Then p.Terminate
  Next
End Sub

' Inbox: text goes to the clipboard, files and folders are moved to the desktop
Sub Receive()
  Dim f, x, to_
  On Error Resume Next
  If fso.FileExists(box & "\yesnas-clip.txt") Then
    Err.Clear
    fso.CopyFile box & "\yesnas-clip.txt", home & "\clip.txt", True
    If Err.Number = 0 Then
      sh.Run "cmd /c clip < """ & home & "\clip.txt""", 0, True
      fso.DeleteFile home & "\clip.txt", True
      fso.DeleteFile box & "\yesnas-clip.txt", True
    End If
  End If
  Err.Clear
  Set f = fso.GetFolder(box)
  If Err.Number <> 0 Then
    box = ""
    Exit Sub
  End If
  For Each x In f.Files
    If Left(LCase(x.Name), 7) <> "yesnas-" Then
      to_ = Spot(x.Name)
      Err.Clear
      x.Copy to_, False
      If Err.Number = 0 Then x.Delete True
    End If
  Next
  For Each x In f.SubFolders
    If Left(LCase(x.Name), 7) <> "yesnas-" Then
      to_ = Spot(x.Name)
      Err.Clear
      x.Copy to_, False
      If Err.Number = 0 Then x.Delete True
    End If
  Next
End Sub

' A location on the desktop with no same-named item
Function Spot(name)
  Dim d, i, base, ext
  d = sh.SpecialFolders("Desktop") & "\"
  base = fso.GetBaseName(name)
  ext = fso.GetExtensionName(name)
  If ext <> "" Then ext = "." & ext
  Spot = d & name
  i = 2
  Do While fso.FileExists(Spot) Or fso.FolderExists(Spot)
    Spot = d & base & " (" & i & ")" & ext
    i = i + 1
  Loop
End Function

' If the script on the NAS has been updated, switch to the new one; a local copy runs, as Windows may ask before running a script from the network
Sub Renew(src)
  On Error Resume Next
  If fso.GetFile(src).Size <> fso.GetFile(me_).Size And Err.Number = 0 Then
    fso.CopyFile src, home & "\next.vbs", True
    If Err.Number = 0 Then
      sh.Run "wscript.exe """ & home & "\next.vbs"" /q"
      WScript.Quit
    End If
  End If
End Sub

Function ReadList()
  Dim d, f
  ReadList = ""
  On Error Resume Next
  For Each d In fso.Drives
    If d.DriveType = 4 Then
      If d.IsReady Then
        If UCase(d.VolumeName) = "YESNAS" Then
          Set f = fso.OpenTextFile(d.DriveLetter & ":\LIST.TXT", 1, False, -1)
          ReadList = f.ReadAll
          f.Close
          If box = "" Then Renew d.DriveLetter & ":\YESNAS.VBS"
        End If
      End If
    End If
  Next
  ' Windows reads the disc as it was at boot; later changes come through the inbox
  If box <> "" Then
    Err.Clear
    Set f = fso.OpenTextFile(box & "\yesnas-list.txt", 1, False, -1)
    If Err.Number = 0 Then
      d = f.ReadAll
      f.Close
      If d <> "" Then ReadList = d
    End If
    If fso.FileExists(box & "\yesnas-script.vbs") Then Renew box & "\yesnas-script.vbs"
  End If
End Function

' List: the first line has the account, password and inbox, the second line the NAS address, and each following line one share and its display name
Sub Update()
  Dim text, lines, login, servers, want, have, i, p, share, letter
  On Error Resume Next
  text = ReadList()
  If text = "" Then Exit Sub
  lines = Split(text, vbCrLf)
  login = Split(lines(0), vbTab)
  servers = Split(lines(1), vbTab)
  If box = "" And UBound(login) > 1 Then
    For i = 0 To UBound(servers)
      p = "\\" & servers(i) & "\" & login(2)
      net.MapNetworkDrive "", p, False, login(0), login(1)
      If fso.FolderExists(p) Then
        box = p
        Exit For
      End If
    Next
  End If
  Set want = CreateObject("Scripting.Dictionary")
  For i = 2 To UBound(lines)
    p = Split(lines(i), vbTab)
    If UBound(p) = 1 Then want(LCase(p(0))) = p(1)
  Next
  Set have = CreateObject("Scripting.Dictionary")
  Set p = net.EnumNetworkDrives
  For i = 0 To p.Count - 2 Step 2
    share = LCase(Mid(p.Item(i + 1), InStrRev(p.Item(i + 1), "\") + 1))
    If Left(share, 3) = "vm-" And p.Item(i) <> "" Then have(share) = p.Item(i)
  Next
  For Each share In have.Keys
    If Not want.Exists(share) Then net.RemoveNetworkDrive have(share), True, True
  Next
  For Each share In want.Keys
    If Not have.Exists(share) Then
      For i = 0 To UBound(servers)
        letter = Free()
        If letter = "" Then Exit Sub
        Err.Clear
        net.MapNetworkDrive letter, "\\" & servers(i) & "\" & share, False, login(0), login(1)
        If Err.Number = 0 Then
          CreateObject("Shell.Application").NameSpace(letter & "\").Self.Name = want(share)
          Exit For
        End If
      Next
    End If
  Next
End Sub

Function Free()
  Dim i, p, j, used
  On Error Resume Next
  Set p = net.EnumNetworkDrives
  Free = ""
  For i = Asc("Z") To Asc("E") Step -1
    used = fso.DriveExists(Chr(i) & ":")
    For j = 0 To p.Count - 2 Step 2
      If UCase(p.Item(j)) = Chr(i) & ":" Then used = True
    Next
    If Not used Then
      Free = Chr(i) & ":"
      Exit Function
    End If
  Next
End Function
