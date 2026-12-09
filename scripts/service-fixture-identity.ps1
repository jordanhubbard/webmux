# Disposable native-service qualification only. Never shipped as a runtime API.
# Retain the exact service identity in memory so data checks and removal after
# service shutdown do not require granting the installing operator data access.
if (-not ('WebMuxServiceFixtureIdentity' -as [type])) {
  Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Linq;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Security.Principal;
using System.Text.RegularExpressions;

public sealed class WebMuxServiceFixtureIdentity : IDisposable {
  [StructLayout(LayoutKind.Sequential)] struct Luid { public uint Low; public int High; }
  [StructLayout(LayoutKind.Sequential)] struct Privileges { public uint Count; public Luid Luid; public uint Attributes; }
  [DllImport("kernel32.dll", SetLastError=true)] static extern IntPtr OpenProcess(uint access, bool inherit, int pid);
  [DllImport("kernel32.dll")] static extern IntPtr GetCurrentProcess();
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool CloseHandle(IntPtr handle);
  [DllImport("advapi32.dll", SetLastError=true)] static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
  [DllImport("advapi32.dll", CharSet=CharSet.Unicode, SetLastError=true)] static extern bool LookupPrivilegeValue(string system, string name, out Luid luid);
  [DllImport("advapi32.dll", SetLastError=true)] static extern bool AdjustTokenPrivileges(IntPtr token, bool disable, ref Privileges state, uint size, out Privileges previous, out uint needed);
  [DllImport("advapi32.dll", SetLastError=true)] static extern bool DuplicateTokenEx(IntPtr token, uint access, IntPtr attributes, int level, int kind, out IntPtr duplicate);
  [DllImport("advapi32.dll", SetLastError=true)] static extern bool ImpersonateLoggedOnUser(IntPtr token);
  [DllImport("advapi32.dll", SetLastError=true)] static extern bool RevertToSelf();
  [DllImport("advapi32.dll", EntryPoint="LogonUserW", CharSet=CharSet.Unicode, SetLastError=true)] static extern bool LogonUser(string user, string domain, IntPtr password, int kind, int provider, out IntPtr token);
  IntPtr token;
  readonly string root, sid;
  WebMuxServiceFixtureIdentity(string root, string sid, IntPtr token) { this.root=root; this.sid=sid; this.token=token; }
  static void Check(bool success) { if (!success) throw new Win32Exception(Marshal.GetLastWin32Error()); }

  static string FixtureRoot(string home) {
    string root=Path.GetFullPath(home).TrimEnd(Path.DirectorySeparatorChar);
    string parent=Path.GetFullPath(Environment.GetFolderPath(Environment.SpecialFolder.CommonApplicationData)).TrimEnd(Path.DirectorySeparatorChar);
    if (!String.Equals(Path.GetDirectoryName(root), parent, StringComparison.OrdinalIgnoreCase) ||
        !Regex.IsMatch(Path.GetFileName(root), @"\Awebmux-service-smoke-[0-9a-fA-F-]{36}\z"))
      throw new InvalidOperationException("Not an owned disposable service fixture home.");
    return root;
  }
  public static WebMuxServiceFixtureIdentity CaptureAccount(string home, string user, string domain, System.Security.SecureString password, string expectedSid) {
    string root=FixtureRoot(home);
    if (!Regex.IsMatch(user??"", @"\Awmx[0-9a-f]{12}\z") ||
        !String.Equals(domain, Environment.MachineName, StringComparison.OrdinalIgnoreCase) || password==null)
      throw new InvalidOperationException("Only the disposable local fixture account may be logged on.");
    new SecurityIdentifier(expectedSid);
    IntPtr secret=IntPtr.Zero, loggedOn=IntPtr.Zero;
    try {
      secret=Marshal.SecureStringToGlobalAllocUnicode(password);
      Check(LogonUser(user, domain, secret, 5, 0, out loggedOn));
      using (WindowsIdentity identity=new WindowsIdentity(loggedOn)) {
        if (identity.User==null || identity.User.Value!=expectedSid)
          throw new InvalidOperationException("Fixture token has an unexpected account SID.");
      }
      var result=new WebMuxServiceFixtureIdentity(root, expectedSid, loggedOn); loggedOn=IntPtr.Zero; return result;
    } finally {
      if (secret!=IntPtr.Zero) Marshal.ZeroFreeGlobalAllocUnicode(secret);
      if (loggedOn!=IntPtr.Zero) CloseHandle(loggedOn);
    }
  }
  public static WebMuxServiceFixtureIdentity Capture(string home, int pid, string expectedSid) {
    string root=FixtureRoot(home);
    if (pid<=0) throw new InvalidOperationException("Missing service fixture process.");
    new SecurityIdentifier(expectedSid);
    IntPtr current=IntPtr.Zero, process=IntPtr.Zero, original=IntPtr.Zero, duplicate=IntPtr.Zero;
    Privileges previous=new Privileges(); bool adjusted=false;
    try {
      // The elevated fixture may inspect only its explicitly selected SCM PID.
      // Restore the operator's original debug privilege state immediately.
      Check(OpenProcessToken(GetCurrentProcess(), 0x28, out current));
      Luid debug; Check(LookupPrivilegeValue(null, "SeDebugPrivilege", out debug));
      Privileges enabled=new Privileges { Count=1, Luid=debug, Attributes=2 }; uint needed;
      Check(AdjustTokenPrivileges(current, false, ref enabled, (uint)Marshal.SizeOf(typeof(Privileges)), out previous, out needed));
      if (Marshal.GetLastWin32Error()==1300) throw new InvalidOperationException("Fixture operator lacks debug privilege.");
      adjusted=true;
      process=OpenProcess(0x1000, false, pid); Check(process!=IntPtr.Zero);
      Check(OpenProcessToken(process, 0xA, out original));
      Check(DuplicateTokenEx(original, 0xC, IntPtr.Zero, 2, 2, out duplicate));
      using (WindowsIdentity identity=new WindowsIdentity(duplicate)) {
        if (identity.User==null || identity.User.Value!=expectedSid)
          throw new InvalidOperationException("Fixture token has an unexpected account SID.");
      }
      var result=new WebMuxServiceFixtureIdentity(root, expectedSid, duplicate); duplicate=IntPtr.Zero; return result;
    } finally {
      if (duplicate!=IntPtr.Zero) CloseHandle(duplicate);
      if (original!=IntPtr.Zero) CloseHandle(original);
      if (process!=IntPtr.Zero) CloseHandle(process);
      try {
        if (adjusted) { Privileges ignored; uint needed; Check(AdjustTokenPrivileges(current, false, ref previous, (uint)Marshal.SizeOf(typeof(Privileges)), out ignored, out needed)); }
      } finally { if (current!=IntPtr.Zero) CloseHandle(current); }
    }
  }
  T AsService<T>(Func<T> action) {
    if (token==IntPtr.Zero) throw new ObjectDisposedException("service fixture identity");
    Check(ImpersonateLoggedOnUser(token));
    try {
      using (WindowsIdentity identity=WindowsIdentity.GetCurrent()) {
        if (identity.User==null || identity.User.Value!=sid) throw new InvalidOperationException("Fixture impersonation identity changed.");
      }
      return action();
    } finally {
      // Never continue operator control under an unintended service identity.
      if (!RevertToSelf()) Environment.FailFast("Cannot restore fixture operator identity.");
    }
  }
  string OwnedPath(string relative) {
    string full=Path.GetFullPath(Path.Combine(root, relative));
    if (!full.StartsWith(root+Path.DirectorySeparatorChar, StringComparison.OrdinalIgnoreCase))
      throw new InvalidOperationException("Fixture path escaped its home.");
    string cursor=root;
    if ((File.GetAttributes(cursor) & FileAttributes.ReparsePoint)!=0) throw new InvalidOperationException("Linked fixture home.");
    foreach (string part in relative.Split(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar)) {
      cursor=Path.Combine(cursor, part);
      if ((File.GetAttributes(cursor) & FileAttributes.ReparsePoint)!=0) throw new InvalidOperationException("Linked fixture data.");
    }
    return full;
  }
  public string ReadApp() { return AsService(()=>File.ReadAllText(OwnedPath("config/app.yaml"))); }
  public bool AuthExists() { return AsService(()=>File.Exists(OwnedPath("config/auth.yaml"))); }
  public Dictionary<string,string> Logs() {
    return AsService(()=> {
      var result=new Dictionary<string,string>();
      foreach (string name in new[]{"WebMux.wrapper.log","WebMux.out.log","WebMux.err.log"}) {
        string file=Path.Combine(root,"logs",name);
        if (!File.Exists(file)) continue;
        file=OwnedPath(Path.Combine("logs",name));
        // These are wrapper/server logs, never XML, credentials or transcripts.
        var info=new FileInfo(file); if (info.Length>4*1024*1024) continue;
        // WinSW/server writers can still own these files while diagnostics run.
        // Sharing their existing write/delete access does not grant data access.
        var tail=new Queue<string>();
        using (var stream=new FileStream(file,FileMode.Open,FileAccess.Read,FileShare.ReadWrite|FileShare.Delete))
        using (var reader=new StreamReader(stream)) {
          string line; long consumed=0;
          while ((line=reader.ReadLine())!=null) {
            consumed+=line.Length;
            if (consumed>4*1024*1024) throw new InvalidOperationException("Fixture log exceeded its read bound.");
            tail.Enqueue(line); if (tail.Count>200) tail.Dequeue();
          }
        }
        string text=String.Join(Environment.NewLine,tail);
        if (text.Length>65536) text=text.Substring(text.Length-65536);
        result.Add(name,text);
      }
      return result;
    });
  }
  public void AssertTranscript(string session, string marker, int lines) {
    if (!Regex.IsMatch(session??"", @"\A[0-9a-fA-F-]{36}\z") || !Regex.IsMatch(marker??"", @"\A[0-9a-f]{16}\z") || lines!=128)
      throw new InvalidOperationException("Invalid transcript fixture receipt.");
    AsService(()=> {
      string dir=OwnedPath(Path.Combine("logs","sessions"));
      string[] files=Directory.GetFiles(dir,"session-"+session+"-*",SearchOption.TopDirectoryOnly);
      if (files.Length!=1) throw new InvalidOperationException("Expected one fixture transcript.");
      string relative=Path.Combine("logs","sessions",Path.GetFileName(files[0]));
      string file=OwnedPath(relative);
      if (new FileInfo(file).Length>1024*1024) throw new InvalidOperationException("Fixture transcript exceeded its bound.");
      string text=Regex.Replace(File.ReadAllText(file), @"\x1b\[[0-?]*[ -/]*[@-~]", "");
      for (int i=0;i<lines;i++) if (!text.Contains(marker+":"+i+":done")) throw new InvalidOperationException("Acknowledged transcript output was lost.");
      if (!Regex.IsMatch(text, @"\[webmux transcript stopped [^\r\n]* reason=shutdown\]\r?\n\z"))
        throw new InvalidOperationException("Transcript shutdown footer is missing.");
      return true;
    });
  }
  static void DeleteTree(string directory) {
    if ((File.GetAttributes(directory) & FileAttributes.ReparsePoint)!=0) { Directory.Delete(directory); return; }
    foreach (string child in Directory.GetFileSystemEntries(directory)) {
      FileAttributes attr=File.GetAttributes(child);
      if ((attr & FileAttributes.Directory)!=0) DeleteTree(child);
      else { if ((attr & FileAttributes.ReadOnly)!=0) File.SetAttributes(child,attr & ~FileAttributes.ReadOnly); File.Delete(child); }
    }
    Directory.Delete(directory);
  }
  public void RemoveHome() {
    AsService(()=> {
      try { File.GetAttributes(root); }
      catch (DirectoryNotFoundException) { return true; }
      catch (FileNotFoundException) { return true; }
      OwnedPath("config"); DeleteTree(root); return true;
    });
  }
  ~WebMuxServiceFixtureIdentity() { Dispose(); }
  public void Dispose() { if (token!=IntPtr.Zero) { CloseHandle(token); token=IntPtr.Zero; } GC.SuppressFinalize(this); }
}
'@
}
