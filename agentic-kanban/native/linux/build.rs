use std::path::PathBuf;
use std::process::Command;

fn main() {
    let manifest_dir = match std::env::var("CARGO_MANIFEST_DIR") {
        Ok(dir) => PathBuf::from(dir),
        Err(err) => panic!("CARGO_MANIFEST_DIR missing: {err}"),
    };
    let out_dir = match std::env::var("OUT_DIR") {
        Ok(dir) => PathBuf::from(dir),
        Err(err) => panic!("OUT_DIR missing: {err}"),
    };
    let resources_dir = manifest_dir.join("resources");
    let manifest = resources_dir.join("usage-rings.gresource.xml");
    let target = out_dir.join("usage-rings.gresource");

    println!("cargo:rerun-if-changed=resources/usage-rings.gresource.xml");
    for name in ["claude.svg", "agy.svg", "opencode.svg"] {
        println!("cargo:rerun-if-changed=resources/icons/{name}");
    }

    let status = Command::new("glib-compile-resources")
        .arg("--sourcedir")
        .arg(&resources_dir)
        .arg("--target")
        .arg(&target)
        .arg(&manifest)
        .status();
    match status {
        Ok(status) if status.success() => {}
        Ok(status) => panic!("glib-compile-resources failed with {status}"),
        Err(err) => panic!("failed to run glib-compile-resources: {err}"),
    }
}
