use std::{
    mem::{size_of, size_of_val, MaybeUninit},
    time::Instant,
};
include!(concat!(env!("OUT_DIR"), "/layout.rs"));
pub struct Sample {
    pub pid: i64,
    pub parent: i64,
    pub name: Vec<u8>,
    pub args: Vec<Vec<u8>>,
    pub stopped: bool,
    pub cpu_ms: i64,
    pub started: i64,
}
fn info(pid: i32) -> Option<libc::proc_taskallinfo> {
    let mut data = MaybeUninit::<libc::proc_taskallinfo>::uninit();
    let bytes = size_of_val(&data) as i32;
    // SAFETY: libproc receives writable, aligned storage for this exact flavor.
    let read = unsafe {
        libc::proc_pidinfo(
            pid,
            libc::PROC_PIDTASKALLINFO,
            0,
            data.as_mut_ptr().cast(),
            bytes,
        )
    };
    if read != bytes {
        return None;
    }
    // SAFETY: only the documented full-size result initializes this integer-only struct.
    let data = unsafe { data.assume_init() };
    // SAFETY: no pointer arguments.
    if data.pbsd.pbi_pid != pid as u32 || data.pbsd.pbi_uid != unsafe { libc::geteuid() } {
        return None;
    }
    Some(data)
}
fn args(pid: i32, buf: &mut [u8]) -> Option<Vec<Vec<u8>>> {
    let mut mib = [libc::CTL_KERN, libc::KERN_PROCARGS2, pid];
    let mut n = buf.len();
    // SAFETY: both slices outlive this call. No replacement value is supplied.
    if unsafe {
        libc::sysctl(
            mib.as_mut_ptr(),
            3,
            buf.as_mut_ptr().cast(),
            &mut n,
            std::ptr::null_mut(),
            0,
        )
    } != 0
    {
        return None;
    }
    super::argv(buf.get(..n)?)
}
#[allow(deprecated)]
pub fn snapshot(until: Instant) -> Option<Vec<Sample>> {
    let mut ids = vec![0i32; 65536];
    // SAFETY: proc_listallpids takes a byte capacity and returns an element count.
    let count =
        unsafe { libc::proc_listallpids(ids.as_mut_ptr().cast(), size_of_val(&ids[..]) as i32) };
    if count <= 0 || count as usize >= ids.len() {
        return None;
    }
    selected(until, &ids[..count as usize])
}

#[allow(deprecated)]
pub fn selected(until: Instant, ids: &[i32]) -> Option<Vec<Sample>> {
    let mut clock = libc::mach_timebase_info { numer: 0, denom: 0 };
    // SAFETY: clock is a writable native timebase struct.
    if unsafe { libc::mach_timebase_info(&mut clock) } != 0 || clock.denom == 0 {
        return None;
    }
    let mut result = Vec::new();
    let mut buffer = vec![0; 262144];
    for &pid in ids {
        if Instant::now() >= until {
            return None;
        }
        let Some(data) = info(pid) else { continue };
        let b = data.pbsd;
        let t = data.ptinfo;
        let ticks = u128::from(t.pti_total_user) + u128::from(t.pti_total_system);
        let cpu_ms = (ticks * u128::from(clock.numer) / u128::from(clock.denom) / 1_000_000)
            .try_into()
            .ok()?;
        let label = if b.pbi_name[0] == 0 {
            &b.pbi_comm[..]
        } else {
            &b.pbi_name[..]
        };
        let name = label
            .iter()
            .copied()
            .take_while(|&c| c != 0)
            .map(|c| c as u8)
            .collect();
        let args = args(pid, &mut buffer).unwrap_or_default();
        let Some(check) = info(pid) else { continue };
        if (check.pbsd.pbi_start_tvsec, check.pbsd.pbi_start_tvusec)
            != (b.pbi_start_tvsec, b.pbi_start_tvusec)
        {
            continue;
        }
        result.push(Sample {
            pid: pid.into(),
            parent: b.pbi_ppid.into(),
            name,
            args,
            stopped: matches!(b.pbi_status, 4 | 5),
            cpu_ms,
            started: b.pbi_start_tvsec.try_into().ok()?,
        });
    }
    Some(result)
}
pub fn close_wait(pids: &[i64], until: Instant) -> Option<usize> {
    let mut count = 0;
    let mut sockets = vec![0u64; SIZE.div_ceil(8)];
    for &id in pids {
        let pid = i32::try_from(id).ok()?;
        let task = info(pid)?;
        let cap = usize::try_from(task.pbsd.pbi_nfiles)
            .ok()?
            .checked_add(32)?;
        if cap > 65536 {
            return None;
        }
        let mut fds = Vec::<libc::proc_fdinfo>::with_capacity(cap);
        let bytes = cap * size_of::<libc::proc_fdinfo>();
        // SAFETY: the vector has room for cap records. Only complete records are exposed.
        let read = usize::try_from(unsafe {
            libc::proc_pidinfo(
                pid,
                libc::PROC_PIDLISTFDS,
                0,
                fds.as_mut_ptr().cast(),
                bytes as i32,
            )
        })
        .ok()?;
        if read == 0 || read >= bytes || read % size_of::<libc::proc_fdinfo>() != 0 {
            return None;
        }
        // SAFETY: checked byte count, no partial record, integer-only fields.
        unsafe { fds.set_len(read / size_of::<libc::proc_fdinfo>()) }
        for fd in fds {
            if Instant::now() >= until {
                return None;
            }
            if fd.proc_fdtype != libc::PROX_FDTYPE_SOCKET as u32 {
                continue;
            }
            // SAFETY: SIZE and offsets are extracted from the target SDK. Storage is 8-byte aligned.
            let n = unsafe {
                libc::proc_pidfdinfo(
                    pid,
                    fd.proc_fd,
                    FLAVOR as i32,
                    sockets.as_mut_ptr().cast(),
                    SIZE as i32,
                )
            };
            if n != SIZE as i32 {
                return None;
            }
            let word = |i: usize| -> Option<usize> {
                if i + 4 > SIZE || i % 4 != 0 {
                    return None;
                }
                Some(((sockets[i / 8] >> (8 * (i % 8))) as u32) as usize)
            };
            if word(KIND)? == TCP && word(STATE)? == WAIT {
                count += 1
            }
        }
        let check = info(pid)?;
        if (task.pbsd.pbi_start_tvsec, task.pbsd.pbi_start_tvusec)
            != (check.pbsd.pbi_start_tvsec, check.pbsd.pbi_start_tvusec)
        {
            return None;
        }
    }
    Some(count)
}
#[test]
fn current_process() {
    let pid = i64::from(std::process::id());
    assert!(snapshot(Instant::now() + std::time::Duration::from_secs(4))
        .unwrap()
        .iter()
        .any(|p| p.pid == pid));
}

#[test]
fn selected_processes_stay_within_requested_set() {
    let until = Instant::now() + std::time::Duration::from_secs(4);
    let pid = i32::try_from(std::process::id()).unwrap();
    assert!(selected(until, &[]).unwrap().is_empty());
    let sample = selected(until, &[pid]).unwrap();
    assert_eq!(sample.len(), 1);
    assert_eq!(sample[0].pid, i64::from(pid));
}
