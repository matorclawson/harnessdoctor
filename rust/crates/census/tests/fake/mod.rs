//! The tmux the sweep's cases run against.

/// A sequence stops at its first failing command, as tmux's does. It is awk and
/// not a shell: on one of the machines that run these cases, starting a shell
/// with the thousand arguments of a long sequence takes much of its second.
pub const TMUX: &str = r#"#!/usr/bin/awk -f
function copy(file,    line) {
	while ((getline line < file) > 0) print line
}
BEGIN {
	d = "{dir}"
	calls = d "/log"
	if (ARGV[1] == "list-panes") {
		print "list" >> calls
		copy(d "/listing")
		while ((getline line < (d "/stderr")) > 0) print line > "/dev/stderr"
		exit {exit}
	}
    # Decode only the two commands emitted by the stdin batch transport.
    # Preserve the contract's per-sequence capture and failure assertions.
    if (ARGV[1] == "source-file" && ARGV[2] == "-") {
        ARGC = 1
        while ((getline line < "/dev/stdin") > 0) {
            n = split(line, fields, " ")
            if (fields[1] == "display-message" && n == 5 && fields[2] == "-t" && fields[3] ~ /^%[0-9]+$/)
                gsub(/'/, "", fields[5])
            else if (fields[1] != "capture-pane" || n != 4)
                exit 2
            for (j = 1; j <= n; j++) ARGV[ARGC++] = fields[j]
        }
    }
    asked = ARGV[1] == "display-message" ? "sequence" : "one"
	for (i = 1; i < ARGC; i++) {
		if (ARGV[i] == "display-message") {
			i += (ARGV[i+1] == "-t" ? 4 : 2)
			print ARGV[i]
		} else if (ARGV[i] == "-t") {
			id = ARGV[++i]
			asked = asked " " id
			if ((getline line < (d "/hangs." id)) >= 0) {
				print asked >> calls
				close(calls)
				system("exec /bin/sleep 5 >/dev/null 2>&1")
				exit 1
			}
			screen = d "/screen." id
			while ((r = (getline line < screen)) > 0) print line
			if (r < 0) {
				print asked >> calls
				print "can't find pane: " id > "/dev/stderr"
				exit 1
			}
			close(screen)
		}
	}
	print asked >> calls
	exit 0
}
"#;
