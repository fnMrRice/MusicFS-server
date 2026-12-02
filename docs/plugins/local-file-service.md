# 本地文件的读取与写入

`musicfs.resource.local` 是随服务端编译的原生读取器，提供 `resource.file.read`、`resource.file.write` 和 `resource.directory.list`。沙箱通过宿主 RPC 访问这些服务。所有请求使用逻辑根 ID 和以斜线分隔的相对路径。

## 通用文件授权

在插件管理中打开本地文件读取插件的「配置」。可读目录和可写目录分别列出已经保存的逻辑标识和 Server 绝对路径。可逐行新增或删除，也可清空其中一组。保存后，两组目录写入 `<dataRoot>/plugin-config/musicfs.resource.local.yaml` 的 `preference`，后续文件请求立即使用新范围。

```yaml
preference:
  readRoots:
    - {id: lyrics, path: /srv/musicfs/lyrics}
    - {id: export, path: /srv/musicfs/export}
  writeRoots:
    - {id: export, path: /srv/musicfs/export}
```

升级已有部署时，将旧 `configuration.readRoots`、`configuration.writeRoots` 中的每行 `标识=目录` 分别移到上面对应的列表，然后删除旧字段。原先为空的字段可以直接删除，新增列表默认为空。保留根标识后，已有实例授权仍指向同一个根。

使用通用文件服务的其他插件在部署 YAML 的对应 `plugins[].instances[]` 下声明可用根。普通本地音乐和 CD 抓轨通过各自的目录选择器选择本插件已授权的可读根或子目录。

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

CD 抓轨直接使用本插件的可读目录。打开「设置抓轨目录」可选择已授权的目录或其子目录。保存可写目录不会赋予 CD 读取权限。普通本地音乐以 `local://标识` 或其子目录引用这些可读根。远程音乐根通过对应读取插件 YAML 的 `locations` 配置，引用格式为 `resource://位置ID`。[CD 抓轨目录设置](../library/work-packages.md#配置-cd-抓轨目录)
