// Publish an authenticated catalog only after all platform assets are public.
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import crypto from 'node:crypto';
import {execFileSync} from 'node:child_process';
const config=JSON.parse(fs.readFileSync(new URL('./update-project.json',import.meta.url),'utf8'));
const tag=process.argv[2];
if(!tag||!/^([a-z]+-)?v[0-9][0-9A-Za-z.+-]*$/.test(tag))throw Error('Invalid release tag');
const secret=process.env.UPDATE_SIGNING_KEY;if(!secret)throw Error('Missing UPDATE_SIGNING_KEY');
const seed=Buffer.from(secret.trim(),'base64');if(seed.length!==32)throw Error('Invalid signing seed');
const privateKey=crypto.createPrivateKey({key:Buffer.concat([Buffer.from('302e020100300506032b657004220420','hex'),seed]),format:'der',type:'pkcs8'});
const publicKey=crypto.createPublicKey({key:Buffer.concat([Buffer.from('302a300506032b6570032100','hex'),Buffer.from(config.publicKey,'base64')]),format:'der',type:'spki'});
if(!crypto.createPublicKey(privateKey).export({type:'spki',format:'der'}).equals(publicKey.export({type:'spki',format:'der'})))throw Error('Signing key does not match pinned public key');
const temp=fs.mkdtempSync(path.join(os.tmpdir(),'publish-updates-'));
const gh=(args)=>execFileSync('gh',args,{encoding:'utf8',stdio:['ignore','pipe','pipe'],maxBuffer:20<<20});
try{
 const release=JSON.parse(gh(['release','view',tag,'--json','assets,body,url','--repo',config.repo]));
 const dir=path.join(temp,'release');fs.mkdirSync(dir);
 gh(['release','download',tag,'--pattern','*.zip','--dir',dir,'--repo',config.repo]);
 for(const asset of release.assets.filter(a=>a.name==='manifest.json'||/^meta_.*\.json$/.test(a.name)))gh(['release','download',tag,'--pattern',asset.name,'--dir',dir,'--repo',config.repo]);
 let previous={schema:1,project:config.project,sequence:0,components:{}};
 const stable=JSON.parse(gh(['api',`repos/${config.repo}/releases?per_page=100`]));
 const exists=stable.some(r=>r.tag_name==='updates-stable');
 if(exists){
  gh(['release','download','updates-stable','--pattern','update-index.json','--dir',temp,'--repo',config.repo]);
  const env=JSON.parse(fs.readFileSync(path.join(temp,'update-index.json'),'utf8'));const payload=Buffer.from(env.payload,'base64');
  if(!crypto.verify(null,payload,publicKey,Buffer.from(env.signature,'base64')))throw Error('Existing catalog signature is invalid');
  previous=JSON.parse(payload);if(previous.project!==config.project||previous.schema!==1)throw Error('Catalog belongs to a different project');
 }
 const catalog={...previous,sequence:Math.max(Date.now(),previous.sequence+1),generated:new Date().toISOString()};
 const platforms=['windows/amd64','darwin/arm64','darwin/amd64'];
 const legacy=fs.existsSync(path.join(dir,'manifest.json'))?JSON.parse(fs.readFileSync(path.join(dir,'manifest.json'),'utf8')):{components:{}};
 const metas=fs.readdirSync(dir).filter(n=>n.startsWith('meta_')).map(n=>JSON.parse(fs.readFileSync(path.join(dir,n),'utf8')));
 const appTag=/^v/.test(tag);
 const ids=appTag?['app',...Object.keys(legacy.components)]:[tag.split('-')[0]];
 for(const id of ids){
  if(id!=='app'&&!config.components[id])throw Error('Unknown component '+id);
  const meta=metas.filter(m=>m.id===id);const old=legacy.components[id];
  const version=id==='app'?tag.slice(1):(old?.version||meta[0]?.version);
  if(!version)throw Error('Missing component version '+id);
  const item={version,revision:meta[0]?.revision||0,protocol:id==='app'?0:1,minApp:config.minApp,notes:release.body||'',page:release.url,assets:{}};
  if(id!=='app'){const sourcePath=id==='scraper'?'python':'tools/fetch-dlre.sh';item.source=execFileSync('git',['rev-parse','HEAD:'+sourcePath],{cwd:path.resolve(import.meta.dirname,'..'),encoding:'utf8'}).trim()}
  if(id==='app'){delete item.minApp;item.requires=config.requirements||Object.fromEntries(Object.keys(config.components).map(id=>[id,{protocol:1,optional:true}]))}
  for(const platform of platforms){
   const [goos,arch]=platform.split('/');const suffix=`_${goos}_${arch}.zip`;
   const names=fs.readdirSync(dir).filter(n=>n.endsWith(suffix)&&!n.includes('_full_')&&n.startsWith((id==='app'?config.slug:id)+'_'));
   if(names.length!==1)throw Error('Expected one asset for '+id+'/'+platform+', got '+names.join(','));
   const name=names[0],bytes=fs.readFileSync(path.join(dir,name));const declared=release.assets.find(a=>a.name===name);
   if(!declared||declared.size!==bytes.length)throw Error('Public asset size mismatch '+name);
   const binary=id==='app'?config.exe:config.components[id];let root,binaryPath;
   if(id==='app') {root=(config.wrapped?config.product+'/':'')+(goos==='darwin'?config.product+'.app':binary+'.exe');binaryPath=goos==='darwin'?root+'/Contents/MacOS/'+binary:root}
   else {root=id;binaryPath=root+'/'+binary+(goos==='windows'?'.exe':'')}
   const platformMeta=meta.find(m=>m.platform===platform);if(meta.length&&(!platformMeta||platformMeta.version!==version))throw Error('Component versions differ across platforms');
   item.assets[platform]={url:`https://github.com/${config.repo}/releases/download/${tag}/${name}`,size:bytes.length,sha256:crypto.createHash('sha256').update(bytes).digest('hex'),root,binary:binaryPath};
  }
  const prior=catalog.components[id]||[];
  const same=prior.find(r=>r.version===version&&r.revision===item.revision);
  // Reusing an unchanged Python component in a new app release is allowed;
  // existing immutable assets stay authoritative for that component version.
  if(same&&id!=='app'&&appTag){if(same.source&&same.source!==item.source)throw Error('Component source changed without a version bump: '+id);continue;}
  if(same&&JSON.stringify(same.assets)!==JSON.stringify(item.assets))throw Error('Version already published; bump the version or revision');
  catalog.components[id]=[item,...prior.filter(r=>!(r.version===version&&r.revision===item.revision))].slice(0,12);
 }
 const payload=Buffer.from(JSON.stringify(catalog));const envelope={payload:payload.toString('base64'),signature:crypto.sign(null,payload,privateKey).toString('base64')};
 const out=path.join(temp,'update-index.json');fs.writeFileSync(out,JSON.stringify(envelope)+'\n');
 if(!exists)gh(['release','create','updates-stable','--title','更新目录','--notes','供应用内更新使用。安装包请选择正式版本。','--latest=false','--repo',config.repo]);
 gh(['release','upload','updates-stable',out,'--clobber','--repo',config.repo]);
 console.log(`Published signed catalog: ${config.project}, sequence ${catalog.sequence}`);
}finally{fs.rmSync(temp,{recursive:true,force:true})}
