use exact_sdui_server::JsonlCompiler;
use std::env;
use std::fs;
use std::path::Path;

fn main() {
    let args: Vec<String> = env::args().collect();
    let src_dir = Path::new(&args[1]);
    let out_dir = Path::new(&args[2]);
    for (src, dst) in [
        ("port-original.jsonl", "article-a.bin"),
        ("port-article-b.jsonl", "article-b.bin"),
        ("port-comparison.jsonl", "comparison.bin"),
    ] {
        let source = fs::read_to_string(src_dir.join(src)).unwrap();
        let (frames, degraded) = JsonlCompiler::compile_document(&source).unwrap();
        assert_eq!(degraded, 0, "{src} degraded");
        let bytes = &frames[frames.len() - 2].bytes;
        fs::write(out_dir.join(dst), bytes).unwrap();
        println!("{dst} {} bytes", bytes.len());
    }
}
