# 本地文件的读取与写入

`musicfs.resource.local` 是随服务端编译的原生读取器，提供 `resource.file.read`、`resource.file.write` 和 `resource.directory.list`。沙箱通过宿主 RPC 访问这些服务。所有请求使用逻辑根 ID 和以斜线分隔的相对路径。

## 通用文件授权

本地资源插件首次初始化后，管理员编辑 `<dataRoot>/plugin-config/musicfs.resource.local.yaml` 中的 `configuration`。每行填写一个逻辑根与绝对目录。例如在 Linux 主机上可以填写：

```yaml
configuration:
  readRoots: |
    lyrics=/srv/musicfs/lyrics
    export=/srv/musicfs/export
  writeRoots: |
    export=/srv/musicfs/export
```

为需要访问文件的插件，在部署 YAML 的对应 `plugins[].instances[]` 下填写：

```yaml
fileAccess:
  readRoots: [lyrics, export]
  writeRoots: [export]
```

只有同时出现在两处、用途相同且通过插件声明权限检查的授权才生效。同一授权重复填写会合并。一个逻辑 ID 对应一个物理目录，读写两处映射也须一致。修改资源插件的配置文件后，后续调用使用新范围。变更部署文件中的实例授权需要重启。宿主拒绝把数据目录、其他插件配置、宿主凭据或程序目录配置为可写根。

每个已注册插件用默认的 `configuration.read` 从 `config` 根读取自己的 `<插件 ID>.yaml`。该根禁止列举和写入。本地资源插件自身另外能从 `serverConfig` 根读取服务端配置文件所在目录。其他插件不能使用此根。

## 宿主协议

| 方法 | 请求 | 响应 |
| --- | --- | --- |
| `host.file.read` | `{"rootId":"lyrics","path":"track.lrc"}` | `{"data":"…"}`，正文以 Base64 编码 |
| `host.file.write` | `{"rootId":"export","path":"track.lrc","data":"…"}` | `{}`，成功后目标文件原子替换 |
| `host.file.list` | `{"rootId":"lyrics","path":".","offset":0,"limit":64}` | `{"names":["track.lrc"],"next":64}`，末页省略 `next` |

单次读写最多 256 KiB，目录每页最多 256 项。禁止绝对路径及 `..` 分段。沙箱在 `host.activate` 和 `host.runtime.get` 得到实例的有效逻辑根。管理接口在 `instances[].runtime` 显示各实例范围，插件层 `runtime` 只汇总各可见实例共有的目标。

已有的音乐扫描读取服务使用部署者的 `resourceLocations` 与实例的 `musicRoots` 界定只读树，读取器必须处于启用状态。配置音乐来源不会给通用文件接口授予写入权限。
