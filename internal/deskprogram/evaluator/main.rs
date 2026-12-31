// One trusted, release-bundled Exact source followed by one typed public surface.
use exact_core_plan::{StyleColumn, host_facts::*};
use exact_plan::Value;
use serde_json::{Value as Json, json};
use std::io::{self, Read};

fn main() {
    let mut request = String::new();
    io::stdin().read_to_string(&mut request).unwrap();
    let (source, row): (String, String) = serde_json::from_str(&request).unwrap();
    let plan = contract::compile(&source).unwrap();
    assert!(plan_reads_surface(&plan, "paper") && validate_surface_record(&plan, "paper", &row));
    let mut facts = HostFacts::default();
    facts.surfaces.insert("paper".into(), row);
    let engine = exact_core_link::boot_at_with_facts(
        plan,
        1,
        Default::default(),
        "/",
        0.,
        StyleColumn::Web,
        Some(facts),
    )
    .unwrap();
    let mut result = json!({});
    for key in [
        "observed", "digest", "ids", "versions", "ranks", "scores", "beats", "slots",
    ] {
        let scalar = |v: &Value| match v {
            Value::Number(n) if n.is_finite() => json!(n),
            _ => json!(v.as_str().unwrap()),
        };
        result[key] = match engine.derive_by_name(key).unwrap() {
            Value::List(items) => Json::Array(items.iter().map(scalar).collect()),
            v => scalar(v),
        }
    }
    println!("{}", result);
}
