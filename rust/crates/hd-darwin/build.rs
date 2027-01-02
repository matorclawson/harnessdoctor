//! Extract constants only. No C object, helper executable or generated bindings on PATH.
use std::{
    env, fs,
    io::Write,
    path::PathBuf,
    process::{Command, Stdio},
};
fn main() {
    println!("cargo:rerun-if-env-changed=SDKROOT");
    if env::var("CARGO_CFG_TARGET_OS").unwrap() != "macos" {
        return;
    }
    let fields = [
        ("SIZE", "sizeof(struct socket_fdinfo)"),
        ("KIND", "offsetof(struct socket_fdinfo,psi.soi_kind)"),
        (
            "STATE",
            "offsetof(struct socket_fdinfo,psi.soi_proto.pri_tcp.tcpsi_state)",
        ),
        ("TCP", "SOCKINFO_TCP"),
        ("WAIT", "TSI_S__CLOSE_WAIT"),
        ("FLAVOR", "PROC_PIDFDSOCKETINFO"),
    ];
    let mut input =
        String::from("#include <stddef.h>\n#include <libproc.h>\n#include <sys/proc_info.h>\n");
    for (name, expr) in fields {
        input.push_str(&format!("const int hd_{name} = {expr};\n"))
    }
    let mut child = Command::new("xcrun")
        .args([
            "--sdk",
            "macosx",
            "clang",
            "-target",
            &env::var("TARGET").unwrap(),
            "-x",
            "c",
            "-S",
            "-emit-llvm",
            "-",
            "-o",
            "-",
        ])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .expect("Apple SDK required");
    child
        .stdin
        .take()
        .unwrap()
        .write_all(input.as_bytes())
        .unwrap();
    let output = child.wait_with_output().unwrap();
    assert!(output.status.success(), "SDK layout unavailable");
    let ir = String::from_utf8(output.stdout).unwrap();
    let mut rust = String::new();
    for (name, _) in fields {
        let line = ir
            .lines()
            .find(|l| l.starts_with(&format!("@hd_{name} =")))
            .expect("SDK constant");
        let value = line
            .split_once("constant i32 ")
            .unwrap()
            .1
            .split(',')
            .next()
            .unwrap()
            .parse::<usize>()
            .unwrap();
        rust.push_str(&format!("const {name}:usize={value};\n"))
    }
    fs::write(
        PathBuf::from(env::var_os("OUT_DIR").unwrap()).join("layout.rs"),
        rust,
    )
    .unwrap();
}
