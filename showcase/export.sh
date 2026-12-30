#!/bin/sh
# sh showcase/export.sh MODEL.json: writes data.js from the database in DATABASE_URL, after demoseed and train.py.
set -e
cd "$(dirname "$0")"
psql "$DATABASE_URL" -At -f export.sql > /tmp/showcase-data.json
node -e '
const fs = require("node:fs");
const data = JSON.parse(fs.readFileSync("/tmp/showcase-data.json", "utf8"));
const model = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
const round = (n) => Math.round(n * 1e5) / 1e5;
model.intercept = round(model.intercept);
for (const k in model.weights) model.weights[k] = round(model.weights[k]);
const orders = { "Suti Kurta": ["fashion", "Indigo cotton kurta", 1299], "Phone Wala": ["mobile", "Tempered glass and case", 649],
  "Harit Plants": ["garden", "Areca palm, 2 feet", 549], "Rasoi Steel": ["kitchen", "Pressure cooker, 5 litre", 2150] };
for (const w of data.websites) [w.cat, w.item, w.amount] = orders[w.name];
fs.writeFileSync("data.js", "// Made-up data from api/cmd/demoseed, and the click model that ml/train.py learned from it.\nconst DATA = "
  + JSON.stringify(data, null, 1) + ";\nconst MODEL = " + JSON.stringify(model) + ";\nif (typeof module !== \"undefined\") module.exports = { DATA, MODEL };\n");
' "$1"
