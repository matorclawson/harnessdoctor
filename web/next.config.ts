// A fixed build ID keeps the export, and so the binary that embeds it, the same from one build to the next.
// Every response is sent with no-store, so no browser keeps an old file under the same name.
export default { output: "export", trailingSlash: true, devIndicators: false, generateBuildId: () => "harnessdoctor" }
