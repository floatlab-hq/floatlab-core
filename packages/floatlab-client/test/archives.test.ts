import {describe,expect,it} from 'bun:test';
import {createApiClient,ApiError} from '../src/api';
describe('stack archive transport',() => {
  it('keeps authenticated export responses streaming and sends raw import blobs',async () => {
    const calls:{url:string;init?:RequestInit}[] = [];
    const data = new Uint8Array([31,139,8,0,255]);
    const api = createApiClient({baseUrl:'https://lab.example',token:'admin',fetch:async (input,init) => {
      calls.push({url:String(input),init});
      return String(input).includes('/export') ? new Response(data,{headers:{'content-type':'application/gzip'}}) : Response.json({operation_id:'op',stack_id:'new',status:'pending'});
    }});
    const response = await api.exportStackArchive('app/one','gzip');
    expect(response).toBeInstanceOf(Response);
    expect(new Uint8Array(await response.arrayBuffer())).toEqual(data);
    expect(new Headers(calls[0]!.init?.headers).get('authorization')).toBe('Bearer admin');
    const file = new Blob([data]);
    await api.importStackArchive(file,'new app','local pool','request-key');
    expect(calls[1]!.url).toContain('/stacks/import?name=new+app&network_pool=local+pool');
    expect(calls[1]!.init?.body).toBe(file);
    expect(new Headers(calls[1]!.init?.headers).get('idempotency-key')).toBe('request-key');
    expect(new Headers(calls[1]!.init?.headers).get('content-type')).toBe('application/octet-stream');
  });
  it('reports structured server errors and network failures',async () => {
    const api = createApiClient({baseUrl:'https://lab.example',fetch:async () => Response.json({error:'Stop this app first'},{status:409})});
    await expect(api.exportStackArchive('app','zstd')).rejects.toMatchObject({message:'Stop this app first',status:409});
    const offline = createApiClient({baseUrl:'https://lab.example',fetch:async () => {throw new Error('Offline')}});
    await expect(offline.exportStackArchive('app','bzip2')).rejects.toBeInstanceOf(ApiError);
  });
  it('preserves binary compressed responses through the direct HTTP API',async () => {
    for (const contentType of ['application/gzip','application/x-bzip2','application/zstd']) {
      const api = createApiClient({baseUrl:'https://lab.example',fetch:async () => new Response(new Uint8Array([0,255]),{headers:{'content-type':contentType}})});
      expect(await api.request('/stacks/app/export')).toEqual(new Uint8Array([0,255]));
    }
  });
});
