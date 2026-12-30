//! Writes down who is in a lift test, away from the request path.

use tokio::sync::mpsc;
use uuid::Uuid;

pub struct Person {
    pub campaign: Uuid,
    pub shopper: String,
    pub held_back: bool,
}

const BATCH: usize = 500;

pub fn start(pool: deadpool_postgres::Pool, failures: prometheus::IntCounter) -> mpsc::Sender<Person> {
    let (tx, mut rx) = mpsc::channel::<Person>(20_000);
    tokio::spawn(async move {
        let mut batch = Vec::with_capacity(BATCH);
        while rx.recv_many(&mut batch, BATCH).await > 0 {
            while let Err(e) = save(&pool, &batch).await {
                failures.inc();
                tracing::error!("lift test people not saved, trying again: {e}");
                tokio::time::sleep(std::time::Duration::from_secs(2)).await;
            }
            batch.clear();
        }
    });
    tx
}

async fn save(pool: &deadpool_postgres::Pool, batch: &[Person]) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
    let campaigns: Vec<Uuid> = batch.iter().map(|p| p.campaign).collect();
    let shoppers: Vec<&str> = batch.iter().map(|p| p.shopper.as_str()).collect();
    let held: Vec<bool> = batch.iter().map(|p| p.held_back).collect();
    pool.get()
        .await?
        .execute(
            "insert into lift_people (campaign_id, shopper_hash, held_back)
             select * from unnest($1::uuid[], $2::text[], $3::bool[]) on conflict do nothing",
            &[&campaigns, &shoppers, &held],
        )
        .await?;
    Ok(())
}
