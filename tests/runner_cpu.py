"""Per-process seconds including reaped children. Darwin layout from the supplied runner adapter."""
import ctypes, os, sys
from pathlib import Path

if sys.platform=='darwin':
    lib=ctypes.CDLL('/usr/lib/libproc.dylib',use_errno=True)
    class Base(ctypes.Structure):
        _fields_=[('numer',ctypes.c_uint32),('denom',ctypes.c_uint32)]
    base=Base()
    assert ctypes.CDLL(None).mach_timebase_info(ctypes.byref(base))==0
    class Usage(ctypes.Structure):
        _fields_=[('uuid',ctypes.c_uint8*16),('v',ctypes.c_uint64*18)]
    def cpu(pid):
        u=Usage()
        if lib.proc_pid_rusage(pid,2,ctypes.byref(u)):raise OSError(ctypes.get_errno(),'proc_pid_rusage')
        return sum(u.v[i] for i in (0,1,10,11))*base.numer/base.denom/1e9
else:
    def cpu(pid):
        row=Path(f'/proc/{pid}/stat').read_text().rsplit(')',1)[1].split()
        return sum(map(int,row[11:15]))/os.sysconf('SC_CLK_TCK')

