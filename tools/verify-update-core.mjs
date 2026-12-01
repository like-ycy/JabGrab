import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
const root=path.resolve(import.meta.dirname,'..');
const lock=JSON.parse(fs.readFileSync(path.join(root,'tools/update-core.lock.json'),'utf8'));
for(const [file,expected]of Object.entries(lock.files)){
 const actual=crypto.createHash('sha256').update(fs.readFileSync(path.join(root,file),'utf8').replace(/\r\n/g,'\n')).digest('hex');
 if(actual!==expected)throw Error('Shared update core differs from pinned version: '+file);
}
console.log('Shared update core verified: '+lock.revision);
