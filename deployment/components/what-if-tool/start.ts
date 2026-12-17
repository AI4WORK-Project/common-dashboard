// SPDX-FileCopyrightText: 2026 AI4Work Project contributors
// SPDX-License-Identifier: MIT
//
// Start of the what-if backend: prepare its database, then run the backend in this process.
// A new database gets the full schema; every start then applies the migrations, which are
// written to be re-runnable, so an older database is brought up to date.
import { SQL } from "bun";
import { readdirSync } from "node:fs";

const DB_DIR = "/usr/src/ai4work/db";
const sql = new SQL(process.env.DATABASE_URL!);

const [{ ready }] = await sql`SELECT to_regclass('public.simulation_sets') IS NOT NULL AS ready`;
if (!ready) {
    console.log("what-if-api: new database, creating the schema");
    await sql.file(`${DB_DIR}/schema.sql`);
}
for (const file of readdirSync(DB_DIR).filter((f) => f.endsWith("_migration.sql")).sort()) {
    await sql.file(`${DB_DIR}/${file}`);
}
await sql.close();
console.log("what-if-api: database ready");

process.chdir("/usr/src/app");
await import("/usr/src/app/src/index.ts");
