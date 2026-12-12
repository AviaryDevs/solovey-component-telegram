import fs from 'node:fs'
import path from 'node:path'
import assert from 'node:assert/strict'
import {createHash} from 'node:crypto'
import {execFileSync} from 'node:child_process'
import {fileURLToPath} from 'node:url'

const root=fileURLToPath(new URL('../',import.meta.url))
assert.equal(process.env.GOWORK,'off','qualification requires GOWORK=off')
assert.ok((process.env.GOFLAGS??'').split(/\s+/).every(flag=>!flag||flag==='-mod=readonly'),'source qualification rejects Go flag substitution')
const {version,references,registryProjectionSHA256}=JSON.parse(fs.readFileSync(path.join(root,'.github/solovey-sources.json')))
assert.equal(version,1)
assert.equal(createHash('sha256').update(JSON.stringify({version,references})).digest('hex'),registryProjectionSHA256)
const own=references['component-telegram.module'],host=references['host.module']
assert.match(own,/^github\.com\/[A-Za-z0-9-]+\/solovey-component-telegram$/)
assert.match(host,/^github\.com\/[A-Za-z0-9-]+\/solovey-host$/)
const mod=JSON.parse(execFileSync('go',['mod','edit','-json'],{cwd:root,encoding:'utf8'}))
assert.equal(mod.Module.Path,own)
assert.ok(!(mod.Replace??[]).length,'source module replacements are forbidden')
assert.deepEqual(Object.fromEntries((mod.Require??[]).map(item=>[item.Path,item.Version])),{[host]:'v0.12.10','github.com/robfig/cron/v3':'v3.0.1'},'unreviewed source module requirements')
if(process.argv[2]==='--race') {
 execFileSync('go',['test','-race','-count=1','./...',`${host}/componentkit/telegram`],{cwd:root,stdio:'inherit'})
 process.exit(0)
}
const source=JSON.parse(fs.readFileSync(path.join(root,'SOURCE_PROVENANCE.json')))
assert.equal(source.component,'telegram')
assert.equal(source.originalCommit,'95f4673dd349fd3ee4220fb32ac675469d685a0b')
assert.equal(createHash('sha256').update(fs.readFileSync(path.join(root,'LICENSE'))).digest('hex'),source.licenseSHA256,'original license changed')
execFileSync('git',['merge-base','--is-ancestor',source.filteredHistoryCommit,'HEAD'],{cwd:root,stdio:'pipe'})
const originalRepo=new URL(source.originalRepository)
assert.equal(originalRepo.origin,'https://github.com')
const originalOwner=/^\/([A-Za-z0-9-]+)\/solovey-ui$/.exec(originalRepo.pathname)?.[1]
assert.ok(originalOwner,'Invalid original source attribution')
const projectedModules=new Set([own,host])
for(const record of source.files) {
 assert.ok(record.destination&&!record.destination.includes('..')&&!path.isAbsolute(record.destination))
 const bytes=fs.readFileSync(path.join(root,record.destination))
 const original=record.destination.endsWith('.go')?bytes.toString('utf8').replace(/(^[ \t]*(?:import[ \t]+)?(?:[.\w]+[ \t]+)?")(github\.com\/[A-Za-z0-9-]+\/solovey-[a-z0-9-]+)(?=\/|")/gm,
  (match,leading,module)=>projectedModules.has(module)?leading+`github.com/${originalOwner}/${module.split('/')[2]}`:match):bytes
 assert.equal(createHash('sha256').update(original).digest('hex'),record.destinationSHA256,`mapped source drift: ${record.destination}`)
}
const transfer=source.transportTransfer
const git=args=>execFileSync('git',args,{cwd:root})
const sha256=bytes=>createHash('sha256').update(bytes).digest('hex')
assert.equal(transfer.repository,'AviaryDevs/solovey-ui')
for (const field of ['sourceCommit','filteredHistoryCommit','relocationCommit']) assert.match(transfer[field],/^[a-f0-9]{40}$/)
for (const commit of [transfer.filteredHistoryCommit,transfer.relocationCommit]) git(['merge-base','--is-ancestor',commit,'HEAD'])
const retained=git(['log','--format=%(trailers:key=Original-Commit,valueonly)',transfer.filteredHistoryCommit]).toString('utf8').trim().split(/\s+/)
assert.equal(retained.length,transfer.commitCount)
assert.equal(new Set(retained).size,transfer.commitCount)
assert.ok(retained.every(origin=>/^AviaryDevs\/solovey-ui@[a-f0-9]{40}$/.test(origin)))
assert.deepEqual(transfer.files.map(({source,destination})=>[source,destination]),[
 ['components/telegram/service/http.go','service/client_transport.go'],
 ['components/telegram/service/settings.go','service/client_settings.go'],
 ['components/telegram/service/telegram_proxy_race_test.go','service/client_transport_test.go'],
])
for (const {source,destination,originalBlob,originalSHA256,destinationSHA256} of transfer.files) {
 const inherited=`${transfer.filteredHistoryCommit}:${source}`, relocated=`${transfer.relocationCommit}:${destination}`
 assert.equal(git(['rev-parse',inherited]).toString().trim(),originalBlob)
 assert.equal(git(['rev-parse',relocated]).toString().trim(),originalBlob)
 assert.equal(sha256(git(['show',relocated])),originalSHA256)
 assert.equal(sha256(fs.readFileSync(path.join(root,destination))),destinationSHA256,`mapped source drift: ${destination}`)
}
const output=execFileSync('go',['list','-deps','-test','-json','./...'],{cwd:root,encoding:'utf8',maxBuffer:16*1024*1024})
const packages=(output.match(/^{[\s\S]*?^}/gm)??[]).map(JSON.parse)
assert.ok(packages.length>0)
const allowed=new Set([own,host,'github.com/robfig/cron/v3'])
for(const pkg of packages)if(pkg.Module){assert.ok(allowed.has(pkg.Module.Path),`unapproved source dependency ${pkg.ImportPath}`);assert.ok(!pkg.Module.Replace,'source module substitution')}
const walk=directory=>fs.readdirSync(directory,{withFileTypes:true}).flatMap(entry=>entry.name==='node_modules'||entry.name.startsWith('.')?[]:entry.isDirectory()?walk(path.join(directory,entry.name)):[path.join(directory,entry.name)])
for(const filename of walk(root).filter(name=>/\.(go|ts|vue)$/.test(name))) {
 const text=fs.readFileSync(filename,'utf8')
 assert.ok(!/github\.com\/[^/]+\/solovey-ui\//i.test(text),`Panel dependency ${filename}`)
 assert.ok(!/from\s+['"]@\//.test(text),`private UI import ${filename}`)
 assert.ok(!/\b(?:M[026][A-C]?|R7|Wave|Phase|Goal)[-_]\w+/.test(text),`development-stage identifier ${filename}`)
}
console.log(JSON.stringify({status:'PASS',packages:packages.length,allowedModules:[...allowed],mappedSources:source.files.length+transfer.files.length,privatePanelImports:0,filteredHistoryPreserved:true}))
