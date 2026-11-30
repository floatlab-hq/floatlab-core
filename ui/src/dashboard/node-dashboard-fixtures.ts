import type { DirectoryApp, HostItem } from './types'

export const designHosts: HostItem[] = ['cavs-main-styled', 'force-majurre', 'fl-main', 'fl-fast'].map((name, index) => ({
  id: `design-node-${index}`, name, health: 'ready', address: `10.42.0.${15 + index}`, apps: [4, 2, 5, 3][index]!,
  cpu: `${[24, 44, 46, 18][index]}%`, memory: [38, 32, 59, 24][index], disk: [29, 55, 64, 19][index],
  networkUtilization: index === 0 ? 29 : 30.476 / 96 * 100,
  networkRate: [7e6, 19.4e6, 11.2e6, 2.5e6][index], replicaStorageBytes: [33, 38, 44, 21][index]! * 2 ** 30, replicaPercent: [26, 30, 34, 16][index],
}))

const rows: [string, number, DirectoryApp['state'], number, number, number, number, number, number[]][] = [
  ['grafana', 0, 'Stopped', 3000, 4.8, 8.2, 2.1, .4, [2]],
  ['prometheus', 0, 'Running', 9090, 12.6, 18.4, 11.3, 1.2, [1, 2]],
  ['traefik', 0, 'Running', 443, 1.7, 2.3, .3, 4.6, [1, 3]],
  ['vaultwarden', 0, 'Paused', 8080, .8, 1.6, .7, .1, [2, 3]],
  ['plex', 1, 'Stopped', 32400, 38.4, 21.7, 24.6, 18.7, [2]],
  ['transmission', 1, 'Running', 9091, 0, 3.2, 13.8, 0, []],
  ['nextcloud', 2, 'Stopped', 8080, 7.3, 12.8, 16.4, 2.8, [0, 3]],
  ['postgres', 2, 'Running', 5432, 5.6, 17.3, 8.2, .8, [0]],
  ['redis', 2, 'Running', 6379, 1.2, 4.1, .2, .3, [3]],
  ['immich', 2, 'Stopped', 2283, 18.9, 14.2, 21.5, 6.4, [1]],
  ['uptime-kuma', 2, 'Stopped', 3001, .6, 2.7, .5, .1, []],
  ['adguard-home', 3, 'Running', 3000, 1.4, 3.6, .4, .7, [0, 1, 2]],
  ['home-assistant', 3, 'Running', 8123, 8.7, 13.4, 4.7, 1.1, [0]],
  ['portainer', 3, 'Stopped', 9000, 0, 0, 1.2, 0, []],
]
export const designApps: DirectoryApp[] = rows.map(([name, hostIndex, state, port, cpu, memory, disk, network, destinations], index) => {
  const host = designHosts[hostIndex]!
  const replicas = destinations.map(index => designHosts[index]!.name)
  return {
    id: name, name, logo: `/assets/dashboard/figma/direction/${name}.svg`,
    hostId: host.id, host: host.name, hostHealth: 'online', state,
    address: `10.42.${hostIndex + 1}.${20 + rows.slice(0, index).filter(row => row[1] === hostIndex).length}`, ports: [String(port)],
    standby: replicas[0] ?? '', backup: replicas[1] ?? '', replicaHosts: replicas, group: 'Sample lab',
    metrics: { cpu, memory, disk, network: network * 1e6 },
    replication: { label: replicas.length ? 'Synced' : 'None', host: replicas[0] },
    backups: { label: replicas[1] ? 'Synced' : 'None', host: replicas[1] },
  }
})
