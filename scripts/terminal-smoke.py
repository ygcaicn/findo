#!/usr/bin/env python3
"""Exercise the built TUI in a real PTY; no terminal color replies are sent."""
import os, pty, select, struct, fcntl, termios, time, tempfile, pathlib, json, shutil, signal, re
binary=os.environ.get('FINDO_SMOKE_BINARY',str(pathlib.Path(__file__).resolve().parents[1]/'bin'/'findo'))
base=pathlib.Path(tempfile.mkdtemp(prefix='findo-terminal-'))
root=base/'root';root.mkdir(); index=base/'sample.fo'
fixture_count=int(os.environ.get("FINDO_SMOKE_FILES","3000"))
for i in range(fixture_count):
 (root/f'file-{i:04d}.txt').write_text('small text')
(root/'sample.pdf').write_text('pdf fixture for metadata only')
def start():
 pid,fd=pty.fork()
 if pid==0:
  # Set the slave size before exec; the child can run before the parent ioctl.
  fcntl.ioctl(0,termios.TIOCSWINSZ,struct.pack('HHHH',32,150,0,0))
  os.environ['HOME']=str(base/'home');(base/'tmp').mkdir(exist_ok=True);os.environ['TMPDIR']=str(base/'tmp');os.environ['TERM']='xterm-256color';os.environ['FINDO_LANG']='en';os.environ['XDG_CONFIG_HOME']=str(base/'config')
  os.execv(binary,[binary,str(root),'--index',str(index),'--lang','en'])
 fcntl.ioctl(fd,termios.TIOCSWINSZ,struct.pack('HHHH',32,150,0,0))
 return pid,fd,bytearray()
def read(fd,out,seconds):
 deadline=time.monotonic()+seconds
 while time.monotonic()<deadline:
  ready,_,_=select.select([fd],[],[],min(.05,max(0,deadline-time.monotonic())))
  if ready:
   try: chunk=os.read(fd,1<<18)
   except OSError: return
   if not chunk:return
   out.extend(chunk)
def until(fd,out,needle,seconds=8):
 deadline=time.monotonic()+seconds
 while time.monotonic()<deadline:
  if needle in out:return True
  read(fd,out,.03)
 return needle in out
pids=[]
try:
 started=time.monotonic();pid,fd,out=start();pids.append(pid)
 # Incremental scans preserve the first focused item, so the final viewport
 # need not start at file-0000 on a slower machine.
 assert until(fd,out,b'file-',60),out[:8000]+out[-2000:]
 assert until(fd,out,f'{fixture_count+1}/{fixture_count+1} files'.encode(),60),out[-2000:]
 os.write(fd,b'g')
 assert until(fd,out,b'file-0000.txt'),out[-2000:]
 read(fd,out,1)
 os.write(fd,b'/.txt\r'); assert until(fd,out,b'Query: .txt'),out[-2000:]
 read(fd,out,.3)
 os.write(fd,b'/\x15.pdf\r');assert until(fd,out,b'Query: .pdf'),out[-2000:]
 read(fd,out,.3)
 pos=len(out);os.write(fd,b'/\x1b[A');read(fd,out,.2)
 assert b'.pdf' in out[pos:],out[-2000:]
 os.write(fd,b'\x1b[B\x1b');read(fd,out,.25)
 os.write(fd,b'q');read(fd,out,1)
 _,status=os.waitpid(pid,0);pids.remove(pid);os.close(fd)
 assert status==0,status
 assert index.exists() and pathlib.Path(str(index)+'.view').exists()
 cold_seconds=time.monotonic()-started
 started=time.monotonic();pid,fd,reopened=start();pids.append(pid)
 assert until(fd,reopened,b'Query: .pdf'),reopened[-2000:]
 reopen_first=time.monotonic()-started
 read(fd,reopened,.5)
 os.write(fd,b'\x1b');read(fd,reopened,.15);os.write(fd,b'q');read(fd,reopened,1)
 _,status=os.waitpid(pid,0);pids.remove(pid);os.close(fd)
 assert status==0,status
 assert json.loads(pathlib.Path(str(index)+'.view').read_text())['visible']>0,'background loading erased the cached first screen'
 partial_counts=sorted(set(int(a) for a,b in re.findall(rb'(\d+)/(\d+) files',out) if 256<int(a)<fixture_count+1))
 if fixture_count>=20000: assert partial_counts,partial_counts  # Must pass 256 before completion; fast scans may need only one timed update.
 print(json.dumps({'files':fixture_count+1,'partial_counts':partial_counts,'cached_first_row_ms':round(reopen_first*1000,2),'fo_bytes':index.stat().st_size,'view_bytes':pathlib.Path(str(index)+'.view').stat().st_size,'status':'passed'},ensure_ascii=False))
 # Only test-created files and isolated HOME/TMPDIR are used.
finally:
 if os.environ.get('FINDO_SMOKE_LOG'):
  pathlib.Path(os.environ['FINDO_SMOKE_LOG']).write_bytes(bytes(locals().get('out',b''))+b'\n--- reopened ---\n'+bytes(locals().get('reopened',b'')))
 for pid in pids:
  try:os.kill(pid,signal.SIGTERM);os.waitpid(pid,0)
  except ProcessLookupError:pass
 shutil.rmtree(base)
