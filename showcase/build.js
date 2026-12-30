// node showcase/build.js: puts data.js and engine.js into page.html, as one file.
const fs = require("node:fs"), path = require("node:path");
const read = (f) => fs.readFileSync(path.join(__dirname, f), "utf8").replace(/^if \(typeof module.*$/m, "");
const page = read("page.html").replace("/*DATA*/", () => read("data.js")).replace("/*ENGINE*/", () => read("engine.js"));
fs.mkdirSync(path.join(__dirname, "dist"), { recursive: true });
fs.writeFileSync(path.join(__dirname, "dist/index.html"), page);
