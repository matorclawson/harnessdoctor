//! The census command on its own, for the cases in `contracts/v1`.

use std::process::ExitCode;

fn main() -> ExitCode {
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    let status = harnessdoctor_census::command::run(
        &args,
        &mut std::io::stdout().lock(),
        &mut std::io::stderr(),
    );
    ExitCode::from(status)
}
