"use strict";
const fs = require("node:fs");
const path = require("node:path");
const {generateKeyPairSync} = require("node:crypto");

if (process.argv.length !== 3) throw new Error("Pass a new private directory outside the checkout");
const dest = path.resolve(process.argv[2]);
const parent = fs.realpathSync(path.dirname(dest));
const root = path.resolve(__dirname,"../..");
if (parent === root || parent.startsWith(root+path.sep)) throw new Error("Choose a directory outside the checkout");
process.umask(0o077);
fs.mkdirSync(dest, {mode:0o700});
const {publicKey,privateKey} = generateKeyPairSync("ed25519");
const options = {mode:0o600,flag:"wx"};
fs.writeFileSync(path.join(dest,"routepanel.rpkey"),privateKey.export({format:"der",type:"pkcs8"}),options);
const publicBytes = Buffer.from(publicKey.export({format:"jwk"}).x,"base64url");
fs.writeFileSync(path.join(dest,"viewer.pub"),publicBytes.toString("hex")+"\n",options);
console.log("已在独立目录生成查看凭证。只用 viewer.pub 打包，保管好 routepanel.rpkey。");
