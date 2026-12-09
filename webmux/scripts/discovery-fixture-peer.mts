export function discoveryPeerTarget(platform: string | undefined) {
  if (platform === undefined || platform === 'linux-arm64') {
    return { goos: 'linux', goarch: 'arm64', kernel: 'Linux', machine: 'aarch64', label: 'Linux ARM64' } as const;
  }
  if (platform === 'darwin-arm64') {
    return { goos: 'darwin', goarch: 'arm64', kernel: 'Darwin', machine: 'arm64', label: 'macOS ARM64' } as const;
  }
  throw new Error('Select linux-arm64 or darwin-arm64 for the authorized native controller');
}

// Executable ownership is checked before process signals or socket inspection.
// Darwin's proc_pidpath identifies the executable rather than trusting argv.
export const ownedPeerAuditPython = String.raw`
import ctypes,errno,json,os,pathlib,subprocess,sys
def peer_executable(pid):
 if pid<=0:raise RuntimeError('invalid owned process PID')
 if sys.platform.startswith('linux'):
  try:return (pathlib.Path('/proc')/str(pid)/'exe').resolve(strict=True)
  except FileNotFoundError:return None
 if sys.platform=='darwin':
  lib=ctypes.CDLL('/usr/lib/libproc.dylib',use_errno=True)
  lib.proc_pidpath.argtypes=[ctypes.c_int,ctypes.c_void_p,ctypes.c_uint32]
  lib.proc_pidpath.restype=ctypes.c_int
  buffer=ctypes.create_string_buffer(4096)
  if lib.proc_pidpath(pid,buffer,len(buffer))>0:return pathlib.Path(os.fsdecode(buffer.value)).resolve(strict=True)
  code=ctypes.get_errno()
  if code in (errno.ESRCH,errno.ENOENT):return None
  raise RuntimeError('cannot verify owned executable: errno '+str(code))
 raise RuntimeError('unsupported native process audit platform')
def owned_peer_pid(root):
 pid=int((root/'pid').read_text())
 if peer_executable(pid)!=(root/'webmux').resolve(strict=True):raise RuntimeError('owned executable mismatch')
 return pid
def owned_peer_udp(root):
 pid=owned_peer_pid(root)
 if sys.platform.startswith('linux'):
  proc=pathlib.Path('/proc')/str(pid);inodes=set()
  for fd in (proc/'fd').iterdir():
   try:target=fd.readlink().as_posix()
   except FileNotFoundError:continue
   if target.startswith('socket:['):inodes.add(target[8:-1])
  owned=[]
  for family in ('udp','udp6'):
   for row in (proc/'net'/family).read_text().splitlines()[1:]:
    fields=row.split()
    if fields[9] in inodes:owned.append({'family':family,'port':int(fields[1].split(':')[1],16)})
 else:
  result=subprocess.run(['/usr/sbin/lsof','-nP','-a','-p',str(pid),'-iUDP','-Fpn'],capture_output=True,text=True,timeout=8)
  if result.stderr or result.returncode not in (0,1):raise RuntimeError('native UDP socket audit incomplete')
  if result.returncode==1:
   if result.stdout:raise RuntimeError('unexpected empty-socket audit output')
   owned=[]
  else:
   lines=result.stdout.splitlines()
   if 'p'+str(pid) not in lines:raise RuntimeError('native UDP audit process mismatch')
   owned=[{'endpoint':line[1:]} for line in lines if line.startswith('n')]
   if not owned:raise RuntimeError('native UDP audit has no socket records')
 if owned_peer_pid(root)!=pid:raise RuntimeError('owned process changed during socket audit')
 return owned
`;
