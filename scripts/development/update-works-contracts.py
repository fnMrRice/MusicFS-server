"""增量维护作品合同，保留其他接口的原有格式及未提交修改。"""

import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def ref(name):
    return {"$ref": f"#/$defs/{name}"}


def text(maximum, minimum=0):
    return {"type": "string", "minLength": minimum, "maxLength": maximum}


def obj(properties):
    return {"type": "object", "additionalProperties": False,
            "required": list(properties), "properties": properties}


def array(items, maximum, unique=False):
    value = {"type": "array", "items": items, "maxItems": maximum}
    if unique:
        value["uniqueItems"] = True
    return value


identifier = {"type": "string", "pattern": "^[a-z][a-z0-9_-]{0,63}$"}
named = obj({"id": identifier, "name": text(128, 1)})
descriptor = obj({
    "id": identifier, "pluginId": text(128, 1), "pluginVersion": text(128, 1),
    "name": text(128, 1), "description": text(2048),
    "creditRoles": array(named, 64, True),
    "externalIdNamespaces": array(named, 64, True),
    "views": {"type": "array", "minItems": 1, "maxItems": 2,
              "uniqueItems": True, "items": {"enum": ["work-list", "work-detail"]}},
})
descriptor["properties"]["library"] = obj({
    "order": {"type": "integer", "minimum": 0},
    "icon": identifier,
    "trackListOptional": {"type": "boolean"},
})
descriptor["properties"]["library"]["properties"]["separateHistory"] = {"type": "boolean", "default": False}
fields = {
    "title": text(256, 1), "description": text(16384),
    "externalIds": array(obj({"namespace": identifier, "value": text(256, 1)}), 32, True),
    "credits": array(obj({"role": identifier, "name": text(256, 1)}), 128, True),
    "tags": array(text(64, 1), 64, True),
}
definitions = {
    "ContentHistoryEntry": obj({"workId": text(128, 1), "workTitle": {"type": "string"},
                                "sourceTrackId": text(128, 1), "trackTitle": {"type": "string"},
                                "recordedAt": ref("Timestamp")}),
    "ContentHistory": obj({"items": {"type": "array", "items": ref("ContentHistoryEntry")}}),
    "ContentType": descriptor,
    "ContentTypes": obj({"items": {"type": "array", "items": ref("ContentType")}}),
    "CreateWork": obj({"contentType": identifier, **fields}),
    "UpdateWork": obj({"expectedRevision": {"type": "integer", "minimum": 1,
                                             "maximum": 9223372036854775806}, **fields}),
    "Work": obj({"workId": text(128, 1), "contentType": identifier, **fields,
                 "showInTrackList": {"type": "boolean"},
                 "revision": {"type": "integer", "minimum": 1},
                 "createdAt": ref("Timestamp"), "updatedAt": ref("Timestamp")}),
    "Works": obj({"items": array(ref("Work"), 100),
                  "nextAfter": {"type": ["string", "null"], "minLength": 1, "maxLength": 128}}),
}
definitions["CueSegment"] = {
    "type": "object", "additionalProperties": False, "required": ["startFrames"],
    "description": "本地音频的 CUE 帧区间，每秒 75 帧。包含起点，不含终点。省略终点播放至文件尾。",
    "properties": {"startFrames": {"type": "integer", "minimum": 0, "maximum": 6479999},
                   "endFrames": {"type": "integer", "minimum": 1, "maximum": 6480000}},
}
disc_track = obj({
    "number": {"type": "integer", "minimum": 1, "maximum": 999,
               "description": "同一碟内唯一的曲号，不同碟可重复。"},
    "composer": text(256), "title": text(256, 1),
})
disc_track["properties"]["source"] = {
    **text(4096), "description": "作品包内相对音频路径。同源多曲必须分别指定互不重叠的 cue。"
}
disc_track["properties"]["cue"] = ref("CueSegment")
disc_track["if"] = {"required": ["cue"]}
disc_track["then"] = {"required": ["source"], "properties": {"source": text(4096, 1)}}
album_disc = obj({
    "number": {"type": "integer", "minimum": 0, "maximum": 999,
               "description": "专辑内唯一的碟号，0 表示未编号。"},
    "tracks": array(disc_track, 999),
})
album_disc["properties"]["coverImage"] = {
    "type": "string", "pattern": "^data:image/(jpeg|png);base64,[A-Za-z0-9+/]+=*$", "maxLength": 699075,
    "description": "本碟封面，图片最多 512 KiB，宽高各不超过 2048 像素。省略时使用专辑封面。",
}
definitions["AlbumDisc"] = album_disc
discs = {**array(ref("AlbumDisc"), 99),
         "description": "CD 分碟资料，编码后总计最多 6 MiB。多碟不使用单碟 discToc。"}
for model in ("CreateWork", "Work"):
    definitions[model]["properties"]["discs"] = discs
definitions["UpdateWork"]["properties"]["discs"] = {
    **discs, "description": "省略保留原分碟资料，传空数组清空。传入多碟时清除原有的单碟 discToc。",
}

definitions["Work"]["properties"]["coverPath"] = {
    "type": "string", "minLength": 1, "readOnly": True, "description": "优先返回显式选用的封面，其次为创建时的封面和资料配图。本地图片返回已鉴权的作品封面路径。",
}
for model in ("CreateWork", "Work"):
    definitions[model]["properties"]["discToc"] = {**text(1200, 3), "description": "CD 作品创建时保存的十进制扇区 TOC。"}
definitions["CreateWork"]["properties"].update({
    "coverImage": {"type": "string", "pattern": "^data:image/(jpeg|png);base64,", "maxLength": 699075,
                   "description": "CD 初始封面，JPEG/PNG 最多 512 KiB，宽高各不超过 2048 像素。与 coverUrl 互斥。"},
    "coverUrl": {"type": "string", "format": "uri", "pattern": "^https://", "maxLength": 4096,
                 "description": "CD 初始在线封面，限刮削插件声明的图片主机。"},
})
for request in ("CreateWork", "UpdateWork"):
    definitions[request]["properties"]["showInTrackList"] = {
        "type": "boolean", "default": False,
        "description": "将本作品的音轨纳入普通曲目列表。只有声明 trackListOptional 的类型可以开启。",
    }


def response(model, description):
    return {"description": description, "content": {"application/json": {
        "schema": {"$ref": f"./http.schema.json#/$defs/{model}"}}}}


def operation(operation_id, model, description, request=None):
    result = {"operationId": operation_id, "description": description,
              "responses": {"201" if operation_id == "createWork" else "200":
                            response(model, description),
                            "default": {"$ref": "#/components/responses/Error"}}}
    if request:
        result["parameters"] = [{"$ref": "#/components/parameters/Idempotency"}]
        result["requestBody"] = {"required": True, "content": {"application/json": {
            "schema": {"$ref": f"./http.schema.json#/$defs/{request}"}}}}
    return result


list_works = operation("listWorks", "Works", "按稳定编号升序分页返回曲库作品摘要，省略分碟资料。查询条件取交集，结果随曲库变化。")
list_works["parameters"] = [
    {"name": name, "in": "query", "schema": schema, "description": description}
    for name, schema, description in [
        ("contentType", identifier, "精确内容类型，可查询已停用类型的资料"),
        ("packageKind", {"enum": ["directory", "cd_dump"]}, "至少有一个指定副本类型的作品，与其他条件取交集；多个包不重复作品"),
        ("q", text(256, 1), "标题、简介、外部编号、署名的字面子串；ASCII 大小写不敏感"),
        ("tag", text(64, 1), "精确标签"), ("credit", text(256, 1), "精确参与者名称"),
        ("after", text(128, 1), "上一页 nextAfter；改变筛选条件应重新从首屏读取"),
        ("limit", {"type": "integer", "minimum": 1, "maximum": 100, "default": 50}, "页面大小"),
    ]
]
paths = {
    "/library/content-history/{type}": {
        "parameters": [{"name": "type", "in": "path", "required": True, "schema": identifier}],
        "get": operation("getContentHistory", "ContentHistory", "按内容类型读取已登录用户的插件私有播放记录。")},
    "/content-types": {"get": operation("listContentTypes", "ContentTypes", "已注册的内容类型。library 声明作品库入口顺序、图标及可选的曲目列表展示。需要登录。")},
    "/works": {"get": list_works,
               "post": operation("createWork", "Work", "按已注册类型创建曲库作品资料。CD 支持分碟编辑，文件关联需单独导入作品包。", "CreateWork")},
    "/works/{id}": {"parameters": [{"$ref": "#/components/parameters/ID"}],
                    "get": operation("getWork", "Work", "读取曲库作品资料及已保存的 CD 分碟信息，允许读取已停用类型的作品。"),
                    "put": operation("updateWork", "Work", "按预期修订替换基础资料。省略 discs 保留原分碟，传空数组清空。类型不可变，旧修订返回 409，同键同参数重放。", "UpdateWork"),
                    "delete": {
                        "operationId": "deleteWork", "description": "标记作品已删除，删除前保存在数据库中的作品资料和包在手动清理时移除。",
                        "x-idempotency": "natural",
                        "responses": {"204": {"description": "已标记删除。"},
                                      "default": {"$ref": "#/components/responses/Error"}},
                    }},
    "/works/{id}/cover": {
        "parameters": [{"$ref": "#/components/parameters/ID"}],
        "get": {"operationId": "getWorkCover", "description": "读取创建作品时保存的本地专辑封面。",
                "responses": {"200": {"description": "已验证的作品封面。", "content": {
                    mime: {"schema": {"type": "string", "format": "binary"}} for mime in ("image/jpeg", "image/png")}},
                    "404": {"$ref": "#/components/responses/Error"}, "default": {"$ref": "#/components/responses/Error"}}}},
}


def add_entries(path, section, additions):
    source = path.read_text(encoding="utf-8")
    document = json.loads(source)
    existing = document[section]
    for key, value in additions.items():
        if key in existing and existing[key] != value:
            raise ValueError(f"Existing contract differs: {key}")
    missing = {key: value for key, value in additions.items() if key not in existing}
    if not missing:
        return
    match = re.search(r'"' + re.escape(section) + r'"\s*:\s*\{', source)
    if not match:
        raise ValueError(f"Missing section: {section}")
    insertion = "\n" + "".join(
        "    " + json.dumps(key) + ": " + json.dumps(value, ensure_ascii=False) + ",\n"
        for key, value in missing.items()
    )
    result = source[:match.end()] + insertion + source[match.end():]
    json.loads(result)
    path.write_text(result, encoding="utf-8", newline="\n")


def sync_entries(path, section, additions):
    """仅替换本脚本维护的单行定义，其余契约格式与内容保持原样。"""
    source = path.read_text(encoding="utf-8")
    existing = json.loads(source)[section]
    for key, value in additions.items():
        if key not in existing or existing[key] == value:
            continue
        pattern = r"^    " + re.escape(json.dumps(key)) + r": .*?,?$"
        line = "    " + json.dumps(key) + ": " + json.dumps(value, ensure_ascii=False) + ","
        source, count = re.subn(pattern, lambda match: line, source, flags=re.M)
        if count != 1:
            raise ValueError(f"Expected a single owned contract line: {key}")
    json.loads(source)
    path.write_text(source, encoding="utf-8", newline="\n")
    add_entries(path, section, additions)


if __name__ == "__main__":
    sync_entries(ROOT / "docs/contracts/http.schema.json", "$defs", definitions)
    sync_entries(ROOT / "docs/contracts/openapi.yaml", "paths", paths)
    print("Work contracts updated")
