use exact_core_plan::{StyleColumn, host_facts::*};
use exact_plan::Value;
use std::io::{self, BufRead};
fn main() {
    let source = std::fs::read_to_string("desk.contract").unwrap();
    let plan = contract::compile(&source).unwrap();
    assert!(plan_reads_surface(&plan, "paper"));
    for row in io::stdin().lock().lines() {
        let row = row.unwrap();
        assert!(row.len() <= MAX_SURFACE_BYTES && validate_surface_record(&plan, "paper", &row));
        let input: serde_json::Value = serde_json::from_str(&row).unwrap();
        let mut facts = HostFacts::default();
        facts.surfaces.insert("paper".into(), row);
        let engine = exact_core_link::boot_at_with_facts(
            plan.clone(),
            1,
            Default::default(),
            "/",
            0.,
            StyleColumn::Web,
            Some(facts),
        )
        .unwrap();
        let Some(Value::Number(seq)) = engine.derive_by_name("observed") else {
            panic!("missing cutoff")
        };
        assert_eq!(Some(*seq), input["cutoff"].as_f64());
        let list = |name: &str| {
            let Some(Value::List(items)) = engine.derive_by_name(name) else {
                panic!("missing list {name}")
            };
            items
                .iter()
                .map(|item| item.as_str().unwrap().to_owned())
                .collect::<Vec<_>>()
        };
        let ids = list("ids");
        let versions = list("versions");
        assert_eq!(ids.len(), versions.len());
        println!(
            "{}",
            ids.iter()
                .zip(versions)
                .map(|(p, r)| format!("{p}@{r}"))
                .collect::<Vec<_>>()
                .join(" ")
        );
    }
}
