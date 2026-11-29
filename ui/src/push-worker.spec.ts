import {readFileSync} from 'node:fs'
import {runInNewContext} from 'node:vm'
import {expect,it,vi} from 'vitest'

type WorkerEvent = {waitUntil(promise:Promise<unknown>):void;data?:{json():unknown};notification?:{close():void;data?:{url?:string}}}
function worker() {
  const handlers:Record<string,(event:WorkerEvent) => void> = {}
  const client = {url:'https://lab.example/',navigate:vi.fn().mockResolvedValue(undefined),focus:vi.fn().mockResolvedValue(undefined)}
  const self = {location:{origin:'https://lab.example'},skipWaiting:vi.fn(),addEventListener:(name:string,handler:(event:WorkerEvent) => void) => {handlers[name] = handler},registration:{showNotification:vi.fn().mockResolvedValue(undefined)},clients:{claim:vi.fn().mockResolvedValue(undefined),matchAll:vi.fn().mockResolvedValue([client]),openWindow:vi.fn().mockResolvedValue(undefined)}}
  runInNewContext(readFileSync('public/floatlab-push.js','utf8'),{self,URL})
  async function emit(name:string,values:Omit<WorkerEvent,'waitUntil'> = {}) {let pending:Promise<unknown> = Promise.resolve();handlers[name]!({...values,waitUntil:promise => {pending = promise}});await pending}
  return {self,client,emit}
}
it('activates without caching API requests and displays payloads as notifications',async () => {
  const {self,emit} = worker()
  await emit('install');await emit('activate')
  expect(self.skipWaiting).toHaveBeenCalledOnce();expect(self.clients.claim).toHaveBeenCalledOnce()
  await emit('push',{data:{json:() => ({id:'notice',title:'Pool warning',body:'Check storage',url:'/stacks'})}})
  expect(self.registration.showNotification).toHaveBeenCalledWith('Pool warning',{body:'Check storage',tag:'notice',data:{url:'/stacks'}})
  await emit('push',{data:{json:() => {throw new Error('Malformed')}}})
  expect(self.registration.showNotification).toHaveBeenLastCalledWith('FloatLab',expect.objectContaining({body:'There is a new FloatLab notification.'}))
})
it('focuses the dashboard while rejecting an external notification click URL',async () => {
  const {self,client,emit} = worker()
  const close = vi.fn()
  await emit('notificationclick',{notification:{close,data:{url:'https://evil.example/phishing'}}})
  expect(close).toHaveBeenCalledOnce()
  expect(client.navigate).toHaveBeenCalledWith('https://lab.example/')
  expect(client.focus).toHaveBeenCalledOnce();expect(self.clients.openWindow).not.toHaveBeenCalled()
})
it('opens a same-origin notification URL when there is no browser window',async () => {
  const {self,emit} = worker()
  self.clients.matchAll.mockResolvedValue([])
  await emit('notificationclick',{notification:{close:vi.fn(),data:{url:'/notifications'}}})
  expect(self.clients.openWindow).toHaveBeenCalledWith('https://lab.example/notifications')
})
