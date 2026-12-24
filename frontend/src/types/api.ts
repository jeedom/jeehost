// JSON contracts used by the web interface. Field names mirror internal/* Go structs.

export interface WebStatus {
  eeprom?: EepromStatus | null;
  power?: TasksPowerRequest | null;
  reboot_schedule?: HostRebootScheduleReport;
  network: NetworkReport;
  cellular?: CellularReport | null;
  version: string;
  commit: string;
  started_at: string;
  host: HostInfo;
  config: ConfigConfig;
  config_source: string;
  observation: boolean;
  warnings: string[];
  jeedom: string;
  tasks_truncated: boolean;
  tasks: TasksTask[];
  installation: DeployReport;
  self_update: UpdateWebStatus;
  image_update?: DeployImageStatus | null;
  container_images?: DeployImageUpdatesStatus | null;
  host_update?: DeployHostStatus | null;
  service_catalog?: DeployServiceDefinition[];
  services?: DeployServiceStatus[];
  docker_services: DeployExternalReport;
  log_sources?: LogSource[];
}

export interface UnattendedStatus {
  frequency: 'daily' | 'weekly' | 'monthly';
  enabled: boolean;
  active: boolean;
  last_update?: string;
  last_run?: string;
  lists_overdue: boolean;
  run_overdue: boolean;
  restart_check_available: boolean;
  reboot_required: boolean;
  updated?: number;
}

export interface HostRebootSchedule {
  enabled: boolean;
  frequency: 'daily' | 'weekly' | 'monthly';
  day: number;
  time: string;
}

export interface HostRebootScheduleStatus {
  settings: HostRebootSchedule;
  next_at?: string;
  timezone?: string;
  clock_error?: string;
  editable: boolean;
}

export type HostRebootScheduleReport = HostRebootScheduleStatus | {error: string};

export interface LogSource {
  id: string;
  label: string;
  group?: string;
}


export interface TasksTask {
  schema_version: number;
  id: string;
  kind: string;
  status: string;
  started_at: string;
  finished_at?: string | null;
  step: string;
  logs: string[];
  error?: string;
}

export interface DeployReport {
  supervision_error?: string;
  core_version?: string;
  core_version_error?: string;
  enabled: boolean;
  reason?: string;
  settings: DeploySettings;
  state?: DeployState | null;
  container_status: string;
  health?: string;
  instance_status: string;
  restart_policy: DockerRestartPolicy;
  exit_code: number;
  container_started_at: string;
  error?: string;
  checked_at: string;
  disk?: DeployDiskResources | null;
  resources?: DockerResources | null;
  resources_error?: string;
}

export interface DeployStorageReport {
  images_bytes: number;
  volumes_bytes: number;
  volumes_complete: boolean;
  reclaimable_bytes: number | null;
  candidates: DeployUnusedImage[];
  revision: string;
}

export interface DeployServiceDefinition {
  setup_hint?: string;
  id: string;
  name?: string;
  error?: string;
  definition?: DeployServiceManifest | null;
  actions: string[];
}

export interface DeployServiceStatus {
  ports?: Record<string, DeployServicePort[]>;
  observation_busy?: boolean;
  parameters?: Record<string, string>;
  containers?: DeployServiceContainerStatus[];
  pending?: boolean;
  removed?: boolean;
  image_history?: DeployPreviousImage[];
  id: string;
  name: string;
  status: string;
  image: string;
  pinned_image?: string;
  pending_image?: string;
  installed: boolean;
  config_ready: boolean;
  error?: string;
  resources?: DockerResources | null;
  resources_error?: string;
  disk?: DeployDiskResources | null;
}

export interface DeployExternalReport {
  containers: DeployExternalContainer[];
  projects: DeployExternalProject[];
  error?: string;
  busy?: boolean;
}

export interface DeployServiceManifest {
  schema_version: number;
  id: string;
  name: string;
  description?: string;
  setup_hint?: string;
  owner?: string;
  parameters?: DeployServiceParameter[];
  containers: DeployServiceContainer[];
}

export interface DeployServiceRequest {
  ports?: Record<string, DeployServicePort[]>;
  confirm?: boolean;
  parameters?: Record<string, string>;
  version?: string;
  versions?: Record<string, string>;
  container?: string;
  image?: string;
}

export interface DeployServiceContainerStatus {
  container_id?: string;
  network?: string;
  ports?: DeployServicePort[];
  id: string;
  name: string;
  status: string;
  image: string;
  pinned_image: string;
  image_history?: DeployPreviousImage[];
  resources?: DockerResources | null;
}

export interface DeployImageTransitionRequest {
  version: string;
  target: string;
  strategy: string;
  instance_id: string;
  confirm: boolean;
  force: boolean;
}

export interface NetworkReport {
  checked_at: string;
  wifi_warning?: string;
  hotspot?: NetworkHotspotReport | null;
  priority?: NetworkPriorityReport | null;
  setup?: NetworkSetupReport | null;
  interfaces: NetworkInterface[];
  scans?: Record<string, NetworkAccessPoint[]>;
  pending?: NetworkChange | null;
  error?: string;
}

export interface NetworkInterface {
  radio?: string;
  name: string;
  wireless: boolean;
  hotspot?: boolean;
  mobile?: boolean;
  up: boolean;
  connected: boolean;
  speed_mbps?: number;
  rx_bitrate_mbps?: number;
  traffic?: NetworkTraffic | null;
  signal_dbm?: number | null;
  addresses: string[];
  manager: string;
  mode: string;
  gateway: string;
  dns: string[];
  dns_configured: string[];
  ssid?: string;
  signal?: number | null;
  reason?: string;
}

export interface NetworkHotspotReport {
  error?: string;
  wpa3_available: boolean;
  wpa3_reason?: string;
  clients: NetworkHotspotClient[];
  clients_known: boolean;
  clients_error?: string;
  reservations?: NetworkHotspotReservation[] | null;
  reservations_error?: string;
  devices: NetworkHotspotDevice[];
  installed: boolean;
  missing?: string[];
  client_configured: boolean;
  enabled: boolean;
  active: boolean;
  interface?: string;
  profile?: string;
  ssid?: string;
  address?: string;
  security?: string;
  reason?: string;
}

export interface CellularReport {
  installed: boolean;
  available: boolean;
  luna_power: boolean;
  modems: CellularModem[];
  settings?: CellularSettings | null;
  phase: string;
  reason?: string;
  checked_at?: string;
}

export interface HostInfo {
  name: string;
  machine_type: string;
  distribution: string;
  release: string;
  architecture: string;
  supported: boolean;
  systemd: boolean;
  free_bytes: number;
  total_bytes: number;
  used_bytes: number;
  storage_path: string;
  resources: HostResources;
  reboot_required: boolean;
  docker: HostDocker;
  checked_at: string;
}

export interface HostTimeStatus {
  chrony_installed: boolean;
  needs_setup: boolean;
  other_services?: string[];
  current_time: string;
  timezone: string;
  timezones?: string[];
  service?: string;
  enabled: boolean;
  synchronized: boolean;
  servers: string[];
  server?: string;
  error?: string;
}

export interface HostBatteryDetails {
  gauge: Record<string, string>;
  charger: Record<string, string>;
}

export interface HostHardware {
  machine_type: string;
  model?: string;
  cpu?: string;
  cpu_count: number;
  frequency_mhz?: number;
  min_frequency_mhz?: number;
  max_frequency_mhz?: number;
  memory_bytes: number;
  swap_bytes: number;
  kernel?: string;
  architecture: string;
  uptime_seconds: number;
  disks: HostHardwareDisk[];
  usb: HostUSBDevice[];
  radios?: {name: string; device: string; eui?: string}[];
  warnings?: string[];
  checked_at: string;
}

export interface MetricsHistory {
  target: string;
  entities: MetricsEntity[];
  points: MetricsPoint[];
  network: MetricsInterfaceHistory[];
  from: string;
  to: string;
  interval_seconds: number;
}

export interface LogsSnapshot {
  logs: string;
  truncated: boolean;
  previous_cursor?: string;
}

export interface DockerContainerDetails {
  Id: string; Name: string; Image: string; Created: string; AppArmorProfile: string; RestartCount: number;
  Config: {Image: string; Hostname: string; User: string; WorkingDir: string; ExposedPorts: Record<string, object>; Tty: boolean; StopTimeout: number | null; Env: {index: number; name: string; empty: boolean}[]};
  HostConfig: {
    NetworkMode: string; PidMode: string; IpcMode: string; UTSMode: string; UsernsMode: string; CgroupnsMode: string;
    Privileged: boolean; ReadonlyRootfs: boolean; AutoRemove: boolean; Init: boolean;
    CapAdd: string[]; CapDrop: string[]; GroupAdd: string[]; SecurityOpt: string[]; DeviceCgroupRules: string[];
    Devices: {PathOnHost: string; PathInContainer: string; CgroupPermissions: string}[];
    RestartPolicy: {Name: string; MaximumRetryCount: number}; Runtime: string; Dns: string[]; DnsSearch: string[]; ExtraHosts: string[];
    PortBindings: Record<string, {HostIp: string; HostPort: string}[]>; Tmpfs: Record<string, string>;
    Memory: number; MemoryReservation: number; MemorySwap: number; NanoCpus: number; CpuQuota: number; CpuPeriod: number; CpuShares: number; ShmSize: number;
    CpusetCpus: string; CpusetMems: string; PidsLimit: number | null; LogConfig: {Type: string};
  };
  Mounts: {Type: string; Name: string; Source: string; Destination: string; Mode: string; Propagation: string; RW: boolean}[];
  State: {Status: string; StartedAt: string; FinishedAt: string; ExitCode: number; OOMKilled: boolean; Health: {Status: string}};
  NetworkSettings: {Networks: Record<string, {IPAddress: string; GlobalIPv6Address: string; Gateway: string; IPv6Gateway: string; MacAddress: string; Aliases: string[]}>};
}

export interface AuthRecoveryStatus {
  csrf_token?: string;
  expires_at: string;
  approved: boolean;
}

export interface EepromStatus {
  usb_current?: string;
  usb_available?: string;
  service_guard?: boolean;
  model: string;
  status: string;
  current?: number;
  available?: number;
  channel?: string;
  package_attempt_at: string;
  checked_at: string;
  package: ProvisionEEPROMPackage;
  stale: boolean;
  reboot_required: boolean;
  protection?: string;
  error?: string;
  plan?: EepromPlan | null;
}

export interface TasksPowerRequest {
  action: string;
  expires_at: string;
}

export interface ConfigConfig {
  schema_version: number;
  web: ConfigWeb;
  api: ConfigWeb;
  tls: ConfigTLS;
}

export interface UpdateWebStatus {
  channel: UpdateChannel;
  enabled: boolean;
  reason?: string;
  state: string;
  result: UpdateResult;
  checked_at?: string | null;
  error?: string;
  worker?: UpdateWorkerRequest | null;
  automatic?: UpdateAutomaticStatus | null;
}

export interface DeployImageStatus {
  status: string;
  reference: string;
  platform: string;
  active: string;
  available?: string;
  index_digest?: string;
  checked_at: string;
  error?: string;
}

export interface DeployImageUpdatesStatus {
  policies: Record<string, DeployImageUpdatePolicy>;
  targets: Record<string, DeployImageUpdateCheck>;
  next_check_at: string;
  timezone: string;
  error?: string;
}

export interface DeployHostStatus {
  status: string;
  packages: ProvisionPackageUpdate[];
  checked_at: string;
  reboot_required: boolean;
  error?: string;
}

export interface DeploySettings {
  schema_version: number;
  image: string;
  timezone: string;
  health_timeout_seconds: number;
}

export interface DeployState {
  preloaded?: DeployLegacyPreloadedImage | null;
  api_key_generation?: string;
  schema_version: number;
  id: string;
  settings: DeploySettings;
  phase: string;
  pinned_image: string;
  image_id?: string;
  image_history?: DeployPreviousImage[];
  container_id?: string;
  mode: string;
  desired: string;
  installed_at?: string | null;
  previous_mode?: string;
  pending_stop?: boolean;
  recovery: DeployRecovery;
  image_change?: DeployImageChange | null;
  host_change?: DeployHostChange | null;
  reset?: DeployResetPlan | null;
}

export interface DockerRestartPolicy {
  Name: string;
  MaximumRetryCount: number;
}

export interface DeployDiskResources {
  bytes: number;
  sampled_at: string;
}

export interface DockerResources {
  cpu_percent: number | null;
  cpu_count: number;
  memory_bytes: number | null;
  memory_limit_bytes: number;
  memory_percent: number | null;
  sampled_at: string;
}

export interface DeployUnusedImage {
  id: string;
  references: string[];
  size_bytes: number;
}

export interface DeployServicePort {
  container: number;
  host: string;
  address?: string;
  protocol?: string;
}

export interface DeployPreviousImage {
  reference: string;
  pinned_image: string;
  image_id: string;
}

export interface DeployExternalContainer {
  id: string;
  name: string;
  image: string;
  status: string;
  project?: string;
  project_id?: string;
  service?: string;
  revision: string;
  actions: string[];
  reason?: string;
  resources?: DockerResources | null;
}

export interface DeployExternalProject {
  id: string;
  name: string;
  revision: string;
  actions: string[];
  reason?: string;
}

export interface DeployServiceParameter {
  id: string;
  label: string;
  type: string;
  default: string;
  required?: boolean;
  hidden?: boolean;
  min?: number | null;
  max?: number | null;
  choices?: string[];
  pattern?: string;
}

export interface DeployServiceContainer {
  entrypoint?: string[];
  capabilities?: string[];
  devices?: DockerDeviceMapping[];
  disable_healthcheck?: boolean;
  web?: DeployServiceWeb | null;
  id: string;
  image: string;
  user?: string;
  command?: string[];
  environment?: Record<string, string>;
  network?: string;
  restart_policy?: string;
  depends_on?: string[];
  ports?: DeployServicePort[];
  local_ports?: DeployServicePort[];
  mounts?: DeployServiceMount[];
}

export interface NetworkPriorityReport {
  selected?: string;
  online: boolean;
  checks_disabled?: boolean;
  checked_at?: string;
  error?: string;
}

export interface NetworkSetupReport {
  installed: boolean;
  active: boolean;
  ready: boolean;
  can_install: boolean;
  reboot_required: boolean;
  pending_reboot: boolean;
  phase: string;
  reason?: string;
  conflicts: string[];
  interfaces: string[];
}

export interface NetworkAccessPoint {
  ssid: string;
  signal: number;
  security: string;
  active: boolean;
}

export interface NetworkChange {
  no_confirmation?: boolean;
  action?: string;
  id: string;
  interface: string;
  deadline: string;
  applied_at: string;
  expected_ip?: string;
  phase: string;
}

export interface NetworkTraffic {
  receive_bytes_per_second: number;
  transmit_bytes_per_second: number;
  sampled_at: string;
  interval_seconds: number;
}

export interface NetworkHotspotClient {
  name?: string;
  mac: string;
  ip?: string;
}

export interface NetworkHotspotReservation {
  mac: string;
  ip: string;
}

export interface NetworkHotspotDevice {
  name: string;
  supported: boolean;
}

export interface CellularModem {
  path: string;
  model: string;
  manufacturer?: string;
  operator?: string;
  state: string;
  unlock?: string;
  signal?: number | null;
}

export interface CellularSettings {
  modem?: string;
  enabled: boolean;
  primary?: string;
  apn: string;
  username?: string;
  has_pin: boolean;
  has_password: boolean;
}

export interface HostResources {
  cpu_percent: number | null;
  cpu_count: number;
  memory_bytes: number | null;
  memory_total_bytes: number;
  memory_percent: number | null;
  battery_percent?: number;
  sampled_at: string;
}

export interface HostDocker {
  state: string;
  version?: string;
  api_version?: string;
  detail: string;
}

export interface HostHardwareDisk {
  name: string;
  model?: string;
  bytes: number;
  removable: boolean;
}

export interface HostUSBDevice {
  port: string;
  bus?: string;
  address?: string;
  name: string;
  vendor_id: string;
  product_id: string;
  speed_mbps?: string;
  devices?: string[];
}

export interface MetricsEntity {
  id: string;
  name: string;
  kind: string;
}

export interface MetricsPoint extends MetricsValues {
  at: string;
}

export interface MetricsInterfaceHistory {
  name: string;
  points: MetricsTrafficPoint[];
}

export interface ProvisionEEPROMPackage {
  installed?: string;
  candidate?: string;
  available: boolean;
  held: boolean;
  checked_at: string;
  error?: string;
}

export interface EepromPlan {
  usb_target?: string;
  config?: Record<string, string>;
  boot_id: string;
  before: number;
  target: number;
  external?: boolean;
}

export interface ConfigWeb {
  address: string;
  port: number;
}

export interface ConfigTLS {
  hostname?: string;
  certificate?: string;
  key?: string;
}

export type UpdateChannel = string;

export interface UpdateResult {
  current: string;
  latest: string;
  available: boolean;
  updated: boolean;
  restarted: boolean;
  published_at?: string | null;
}

export interface UpdateWorkerRequest {
  schema_version: number;
  id: string;
  version: string;
  channel?: UpdateChannel;
  started_at: string;
  finished_at?: string | null;
  status: string;
  error?: string;
  automatic?: boolean;
}

export interface UpdateAutomaticStatus {
  enabled: boolean;
  reason?: string;
  next_check_at?: string | null;
  last_check_at?: string | null;
  message?: string;
  error?: string;
  blocked_versions?: string[];
}

export interface DeployImageUpdatePolicy {
  enabled: boolean;
  time: string;
  stable_hours: number;
}

export interface DeployImageUpdateCheck {
  name: string;
  identity: string;
  status: string;
  images?: Record<string, DockerManifest>;
  fingerprint?: string;
  first_seen_at: string;
  checked_at: string;
  blocked?: string;
  last_attempt?: string;
  error?: string;
}

export interface ProvisionPackageUpdate {
  name: string;
  version: string;
}

export interface DeployLegacyPreloadedImage {
  schema_version: number;
  reference: string;
  platform: string;
  image_id: string;
  manifest: DockerManifest;
}

export interface DeployRecovery {
  failures: number;
  failure_since: string;
  attempts: number;
  next_attempt: string;
  grace_until: string;
  healthy_since: string;
  suspended: boolean;
  reason?: string;
  last_attempt: string;
  last_result?: string;
}

export interface DeployImageChange {
  strategy?: string;
  backup_id?: string;
  backup_sha256?: string;
  reset_instance_id?: string;
  reference?: string;
  api_boot_rotation?: boolean;
  api_key_generation?: string;
  target: string;
  image_id: string;
  container_id?: string;
  phase: string;
  mode: string;
  previous_mode?: string;
  was_running: boolean;
}

export interface Diagnosis {
  core_version?: string;
  image_core_version?: string;
  core_issue?: 'version'|'config'|'composer';
  task: string;
  instance_id: string;
  container_id: string;
  checked_at: string;
  checks: Record<string, 'ok'|'error'|'different'|'version'|'composer'|'unknown'|'safe'|'stopped'>;
  free_mib: number;
}

export interface DeployHostChange {
  repair?: {action: string};
  mode: string;
  previous_mode?: string;
  was_running: boolean;
}

export interface DeployResetPlan {
  confirmed: boolean;
  phase: string;
  instance_id: string;
  container_id?: string;
  mode: string;
  previous_mode?: string;
  was_running: boolean;
}

export interface DockerDeviceMapping {
  PathOnHost: string;
  PathInContainer: string;
  CgroupPermissions: string;
}

export interface DeployServiceWeb {
  port: number;
  scheme?: string;
  path?: string;
}

export interface DeployServiceMount {
  type: string;
  source?: string;
  target: string;
  read_only?: boolean;
}

export interface MetricsValues {
  cpu_percent: number | null;
  memory_bytes: number | null;
  disk_bytes: number | null;
  battery_percent?: number;
}

export interface MetricsTrafficPoint extends MetricsTrafficValues {
  at: string;
}

export interface DockerManifest {
  digest: string;
  index_digest?: string;
  config_digest: string;
}

export interface MetricsTrafficValues {
  receive_bytes_per_second: number | null;
  transmit_bytes_per_second: number | null;
}

export interface SessionInfo {
  authenticated: boolean;
  recovery_available?: boolean;
  ssh_keys_available?: boolean;
  must_change_password?: boolean;
  csrf_token?: string;
  expires_at?: string;
}
export interface Accounts { instance_id: string; users: string[] }
export interface Backups { backups: {name: string; size: number; modified_at: string; revision: string}[]; error?: string }
export interface SSHKey { name: string; fingerprint: string; type: string; managed: boolean }
export interface TLSInfo { fingerprint: string; custom: boolean }
export interface EnvironmentValue { index: number; name: string; value: string }
