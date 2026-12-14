// Build only the selected component; never rebuild the Go desktop application.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
const root=path.resolve(import.meta.dirname,'..');
const config=JSON.parse(fs.readFileSync(path.join(root,'tools/update-project.json'),'utf8'));
const tag=process.argv[2];const match=/^(scraper|dlre)-v(.+?)(?:-r(\d+))?$/.exec(tag||'');if(!match)throw Error('Use scraper-vX.Y.Z or dlre-vX.Y.Z-rN');
const [,id,wanted,revision]=match;if(!config.components[id])throw Error('Component not supported');
const goos=process.platform==='win32'?'windows':process.platform==='darwin'?'darwin':null;const arch=process.arch==='arm64'?'arm64':'amd64';if(!goos)throw Error('Unsupported build platform');
const run=(file,args,cwd=root)=>execFileSync(file,args,{cwd,stdio:'inherit'});
const capture=(file,args,cwd=root)=>execFileSync(file,args,{cwd,encoding:'utf8'}).trim();
let source,version;
if(id==='scraper'){
 const py=path.join(root,'python');const pkg=config.project==='grabber'?'jab_scrape':'scraper';
 version=capture('uv',['run','--frozen','python','-c','import runpy,sys; print(runpy.run_path(sys.argv[1])["__version__"])',`src/${pkg}/_version.py`],py);
 if(version!==wanted)throw Error(`Source version ${version} does not match tag ${wanted}`);
 run('uv',['sync','--frozen'],py);
 run('uv',['run','--frozen','pyinstaller','packaging/pyinstaller.spec','--noconfirm','--distpath','build/pyi/dist','--workpath','build/pyi/work'],py);
 source=path.join(py,'build/pyi/dist',config.components.scraper);
}else{
 const platform=goos==='windows'?'win-x64':arch==='arm64'?'osx-arm64':'osx-x64';
 run('bash',['tools/ci-fetch-dlre.sh',platform]);source=path.join(root,'third_party/dlre',`${goos}-${arch}`);
}
const binary=config.components[id]+(goos==='windows'?'.exe':'');
const versionArgs = id === 'scraper' && config.project === 'video_library' ? ['version'] : ['--version'];
version=wanted;
const stage=fs.mkdtempSync(path.join(os.tmpdir(),'component-'));const dest=path.join(stage,id);
const out=path.join(root,'dist/release');fs.mkdirSync(out,{recursive:true});
const name=`${id}_${version}${revision?'-r'+revision:''}_${goos}_${arch}.zip`;const zip=path.join(out,name);
try{
 fs.cpSync(source, dest, {recursive: true, verbatimSymlinks: true});
 // A CI path can resolve on the builder and still break every downloaded copy.
 const packageRoot = fs.realpathSync(dest);
 for (const entry of fs.readdirSync(dest, {recursive: true, withFileTypes: true})) {
   if (!entry.isSymbolicLink()) continue;
   const link = path.join(entry.parentPath, entry.name);
   const rel = path.relative(packageRoot, fs.realpathSync(link));
   if (path.isAbsolute(fs.readlinkSync(link)) || rel === '..' || rel.startsWith('..' + path.sep) || path.isAbsolute(rel)) {
     throw Error('Component contains a non-portable symlink: ' + link);
   }
 }
 const output = capture(path.join(dest, binary), versionArgs);
 let actual;
 try {
   const reported = JSON.parse(output);
   actual = reported.scraper || reported.version;
 } catch {
   actual = output.match(/\b\d+\.\d+\.\d+(?:-[\w.-]+)?(?:\+[\w.-]+)?\b/)?.[0];
 }
 if (!actual || actual.split('+')[0] !== wanted) {
   throw Error('Built component version differs from tag: ' + output);
 }
 fs.rmSync(zip, {force: true});
 if(goos==='windows')run('powershell.exe',['-NoProfile','-Command','& { param($src,$dst) Compress-Archive -Path $src -DestinationPath $dst -Force }',dest,zip]);
 else run('zip',['-qry','-X',zip,id],stage);
 fs.writeFileSync(path.join(out,`meta_${id}_${goos}_${arch}.json`),JSON.stringify({id,version,revision:Number(revision||0),protocol:1,platform:`${goos}/${arch}`,binary:config.components[id]})+'\n');
}finally{fs.rmSync(stage,{recursive:true,force:true})}
console.log('Built '+name);
