# 插件的执行模式与授权

Server 为每个已注册的插件 ID 装配一种实现。插件身份包含稳定的 `id`、多语言显示名 `name`、多语言说明 `description`、类型数组 `type` 和单值 `execution`。例如，本地音乐来源的执行声明为 `"type": ["music-source"], "execution": "sandbox"`。注册表确定可用的执行器，角色协议约束宿主提供的业务方法。类型、目标地址和权限由宿主核验。

| 执行声明 | Server 如何启动 | 需要审核的内容 |
| --- | --- | --- |
| `sandbox` | 校验 Wasm 制品的 SHA-256，在 wazero 中启动 WASI 实例。宿主提供协议管道，不预开目录、套接字或环境变量 | Wasm 模块、声明的类型、所需宿主方法与资源范围 |
| `native` | 调用可信装配注册的唯一原生实现。编译内实现随 Server 一起构建和审核。注册为外部原生程序的目录插件须另获部署授权 | 原生代码可以使用 Server 操作系统账户的权限。对外部原生程序，部署者须明确批准插件 ID 和制品摘要 |

`musicfs.resource.local` 是直接访问磁盘的原生资源提供者，`musicfs.plugin.source.localfiles` 是消费资源的沙箱音乐来源。SQLite 和 PostgreSQL 都固定为 `native`。CD 专辑、在线平台、解码、刮削、存储及媒体算法仍使用原生实现。Wasm 缺失或校验失败时，Local Files 无法启动。部署 YAML 中的 `plugins[].execution` 会被拒绝。管理页只读展示插件声明。

## 声明与生效值

插件身份中的 `name` 和 `description` 均使用语言映射，`common` 是必填的回退文案，例如 `{"common":"Local files","zh_CN":"本地文件"}`。权限和字段说明也可提供翻译。插件发行版本由握手的 `pluginVersion` 提供。

`permission.provides` 是一棵树。字符串表示叶子，对象的 `name` 标识分组或叶子，`children` 列出下级。两者都可通过对象的 `description` 提供多语言说明。`permission.requires` 中的字符串以及省略 `required` 的对象都是必需权限。只有 `{"name":"network.http","required":false}` 这样显式标注的依赖才可选。一个依赖表达式至多包含一个末尾的 `*`，例如 `resource.directory.*`。

Server 根据本次启动的完整目录解析提供者和依赖，并检查实际授权范围。角色握手核验通过后，Server 使用 `host.activate` 向插件发送生效值。插件可调用 SDK 的 `Peer.RuntimeValues()` 读取。以下为回复结构示例。

```json
{
  "execution": "sandbox",
  "permission": {
    "configuration.read": {"granted": true},
    "database.read": {"granted": true},
    "resource.file.read": {"granted": true, "scope": ["music"]},
    "network.http": {"granted": false}
  },
  "preference": {"display.views": ["albums", "tracks"]},
  "configuration": {"service.region": "cn"}
}
```

管理接口 `GET /api/v1/admin/plugins` 同时返回 `items[].plugin` 的字段声明和 `items[].runtime` 的实际值。管理页按声明渲染控件，按生效值填充。每个插件的文件为 `<dataRoot>/plugin-config/<pluginId>.yaml`。网页可保存 `preference`，`configuration` 由管理员手工编辑。两组字段 ID 共享命名空间。支持文本 `text`、整数 `number`、小数 `decimal`、开关 `option`、单选 `selection`、多选 `multiselection` 和目录列表 `directoryList`。选择项来自 `selections`，多选按首次出现顺序自动去重。 目录列表以 `{id, path}` 表示每个条目。

安装、移除及启停都在重启后生效。失去最后一个必需权限提供者的插件会被连带禁用，管理操作返回 `affectedPlugins`。页面的“权限缺失”可以展开查看 `missingPermissions`。可选权限缺失不阻止启动。

## 实例默认可读取的内容

| 方法 | 请求 | 范围 |
| --- | --- | --- |
| `host.config.get` | `{}` | 实例业务设置和插件的实际偏好、只读配置 |
| `host.database.get` | `{"key":"cursor"}` | 该插件 ID 和实例 UUID 对应的私有键值记录 |

身份由宿主在启动时绑定。读取调用不接受其他插件 ID、实例 UUID、任意 SQL 或全局配置路径。目录来源另外通过宿主管理的根授权和扫描任务访问音乐文件。私有状态的写入由各角色已有的业务协议约束。

通用文件访问由原生本地文件插件提供。目录配置、实例授权与请求示例见[本地文件的读取与写入](local-file-service.md)。

## 沙箱的出站网络

沙箱需先声明 `network.http`、`network.websocket`、`network.tcp` 或 `network.udp` 等所需权限。默认没有网络目标。部署者可在对应 `plugins[]` 条目下增加 `network`。HTTP 和 WebSocket 按协议、主机和端口授权。TCP 和 UDP 按协议及主机端口分别授权。

```yaml
network:
  http: ["https://api.example.org"]
  websocket: ["wss://events.example.org"]
  tcp: ["service.example.org:443"]
  udp: ["service.example.org:9000"]
```

插件收到 `ACCESS_DENIED` 后可以通过 `host.permissions.request` 提交协议和目标，例如 `{"protocol":"http","target":"https://api.example.org"}`。未批准时返回 `{"granted":false}` 并记录申请。部署者审核目标并更新配置，重启 Server 后生效。申请本身不会打开连接。

HTTP 通过 `host.http.request` 发送，请求与响应正文上限均为 256 KiB。宿主返回重定向响应，后续目标需要单独通过检查。TCP、UDP、WS 和 WSS 使用 `host.socket.open/read/write/close`，每个实例最多同时持有四个连接，每次读写上限 64 KiB。宿主按实例分配连接句柄并在退出时回收。域名只拨号到已解析的公网地址，部署者可按具体 IP 授权内网服务。

## 原生制品授权

注册为外部原生程序的实现需要 `executable` 和 `sha256`，同时还要有独立的 `unsandboxed` 授权，其中 `pluginId` 和 `sha256` 必须与待执行制品一致。宿主执行已校验的字节。更换制品需要重新审核并更新授权。给沙箱实现填写这项授权会导致配置错误。
