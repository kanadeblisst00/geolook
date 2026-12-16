#!/usr/bin/env python3
"""Push one image from a ``docker image save`` archive without creating a tag.

The Docker daemon's default Buildx driver cannot use ``push-by-digest``.  This
helper keeps the native-daemon build path (and its preloaded base images), but
uploads the config, compressed layers, and schema-v2 manifest directly through
the Registry HTTP API.  The manifest is addressed only by its digest; a later
job can combine two such manifests into the single public multi-architecture
tag.
"""

from __future__ import annotations

import argparse
import base64
import gzip
import hashlib
import http.client
import json
import os
import re
import shutil
import sys
import tarfile
import tempfile
import zlib
from pathlib import Path
from typing import BinaryIO
from urllib.parse import parse_qsl, quote, urlencode, urljoin, urlsplit, urlunsplit
from urllib.request import parse_http_list


MANIFEST_MEDIA_TYPE = "application/vnd.docker.distribution.manifest.v2+json"
CONFIG_MEDIA_TYPE = "application/vnd.docker.container.image.v1+json"
LAYER_MEDIA_TYPE = "application/vnd.docker.image.rootfs.diff.tar.gzip"
REPOSITORY_RE = re.compile(r"^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$")
DIGEST_RE = re.compile(r"^sha256:[0-9a-f]{64}$")


def sha256_file(path: Path) -> tuple[str, int]:
    digest = hashlib.sha256()
    size = 0
    with path.open("rb") as stream:
        while chunk := stream.read(1024 * 1024):
            digest.update(chunk)
            size += len(chunk)
    return f"sha256:{digest.hexdigest()}", size


def write_bytes(path: Path, content: bytes) -> tuple[str, int]:
    path.write_bytes(content)
    return sha256_file(path)


def validate_layer_tar(stream: BinaryIO, size: int) -> None:
    """Validate the uncompressed tar without extracting or rewriting its bytes."""
    if size < 1024 or size % 512:
        raise ValueError("layer tar 长度无效或已截断")
    stream.seek(0)
    # Deliberately disable compression detection: gzip(gzip(tar)) is not a layer.
    with tarfile.open(fileobj=stream, mode="r:") as layer:
        for member in layer:
            if member.offset_data + member.size > size:
                raise ValueError("layer tar 文件内容已截断")
        end = layer.offset
    # tarfile can silently stop at an invalid later header. Require the standard
    # two zero end blocks and only zero padding after the last valid member.
    stream.seek(end)
    if size - end < 1024:
        raise ValueError("layer tar 缺少结束块")
    while chunk := stream.read(1024 * 1024):
        if chunk.strip(b"\0"):
            raise ValueError("layer tar 包含无效头部或非零尾部")


def compress_layer(source: BinaryIO, destination: Path, expected_diff_id: str) -> tuple[str, int]:
    """Normalize classic/OCI-backed docker-save layers to exactly one gzip."""
    magic = source.read(4)
    source.seek(0)
    is_gzip = magic.startswith(b"\x1f\x8b")
    if magic == b"\x28\xb5\x2f\xfd":
        raise ValueError("不支持 zstd layer；请导出 tar 或 gzip layer，不能将 zstd 再压缩为 gzip")

    # Spool one uncompressed layer on disk to bound memory and validate its
    # entire payload (including gzip CRC/trailer) before preparing any upload.
    with tempfile.TemporaryFile(dir=destination.parent) as raw:
        digest = hashlib.sha256()
        uncompressed = gzip.GzipFile(fileobj=source, mode="rb") if is_gzip else source
        try:
            while chunk := uncompressed.read(1024 * 1024):
                digest.update(chunk)
                raw.write(chunk)
        finally:
            if is_gzip:
                uncompressed.close()
        actual_diff_id = f"sha256:{digest.hexdigest()}"
        if actual_diff_id != expected_diff_id:
            raise ValueError(f"layer DiffID 不一致: {actual_diff_id}，期望 {expected_diff_id}")
        validate_layer_tar(raw, raw.tell())

        with destination.open("wb") as output:
            if is_gzip:
                # Retain the original compressed blob and its Registry digest.
                source.seek(0)
                shutil.copyfileobj(source, output, length=1024 * 1024)
            else:
                raw.seek(0)
                with gzip.GzipFile(filename="", mode="wb", fileobj=output, mtime=0) as compressed:
                    shutil.copyfileobj(raw, compressed, length=1024 * 1024)
    return sha256_file(destination)


class RegistryError(RuntimeError):
    pass


class RegistryClient:
    def __init__(self, registry: str, repository: str, username: str, password: str) -> None:
        if "://" in registry:
            base = registry.rstrip("/")
        else:
            base = f"https://{registry.rstrip('/')}"
        parsed = urlsplit(base)
        if parsed.scheme not in {"http", "https"} or not parsed.netloc or parsed.path:
            raise ValueError(f"无效 Registry 地址: {registry}")
        if not REPOSITORY_RE.fullmatch(repository):
            raise ValueError(f"无效镜像仓库路径: {repository}")

        self.base = base
        self.registry_origin = (parsed.scheme, parsed.netloc)
        self.repository = repository
        credentials = base64.b64encode(f"{username}:{password}".encode()).decode()
        self.basic_authorization = f"Basic {credentials}"
        self.bearer_authorization: str | None = None

    def _connection(self, url: str) -> tuple[http.client.HTTPConnection, str]:
        parsed = urlsplit(url)
        if parsed.scheme == "https":
            connection: http.client.HTTPConnection = http.client.HTTPSConnection(parsed.netloc, timeout=120)
        elif parsed.scheme == "http":
            connection = http.client.HTTPConnection(parsed.netloc, timeout=120)
        else:
            raise RegistryError(f"Registry 返回了不支持的 URL: {url}")
        path = parsed.path or "/"
        if parsed.query:
            path += f"?{parsed.query}"
        return connection, path

    def _fetch_bearer_token(self, challenge: str) -> None:
        scheme, separator, raw_parameters = challenge.partition(" ")
        if not separator or scheme.lower() != "bearer":
            raise RegistryError("Registry 拒绝认证，且未返回 Bearer challenge")

        parameters: dict[str, str] = {}
        for item in parse_http_list(raw_parameters):
            key, separator, value = item.partition("=")
            if separator:
                parameters[key.strip()] = value.strip().strip('"')

        realm = parameters.get("realm")
        if not realm:
            raise RegistryError("Registry Bearer challenge 缺少 realm")
        parsed_realm = urlsplit(realm)
        if (parsed_realm.scheme, parsed_realm.netloc) != self.registry_origin:
            raise RegistryError("Registry token realm 为跨源 URL，已拒绝发送认证信息")
        query = [(key, parameters[key]) for key in ("service", "scope") if parameters.get(key)]
        token_url = realm
        if query:
            token_url += ("&" if "?" in token_url else "?") + urlencode(query)

        connection, path = self._connection(token_url)
        try:
            connection.request("GET", path, headers={"Authorization": self.basic_authorization})
            response = connection.getresponse()
            payload = response.read()
            if response.status != 200:
                raise RegistryError(f"Registry token 请求失败: HTTP {response.status}")
        finally:
            connection.close()

        token_data = json.loads(payload)
        token = token_data.get("token") or token_data.get("access_token")
        if not isinstance(token, str) or not token:
            raise RegistryError("Registry token 响应缺少 token")
        self.bearer_authorization = f"Bearer {token}"

    def request(
        self,
        method: str,
        url: str,
        expected: set[int],
        *,
        body_path: Path | None = None,
        body_bytes: bytes | None = None,
        content_type: str | None = None,
        response_path: Path | None = None,
    ) -> tuple[int, dict[str, str], bytes]:
        if body_path is not None and body_bytes is not None:
            raise ValueError("body_path 与 body_bytes 不能同时使用")
        parsed_url = urlsplit(url)
        if (parsed_url.scheme, parsed_url.netloc) != self.registry_origin:
            raise RegistryError("Registry 返回了跨源 URL，已拒绝发送认证信息")

        for attempt in range(2):
            headers = {
                "Accept": MANIFEST_MEDIA_TYPE,
                "Authorization": self.bearer_authorization or self.basic_authorization,
                "User-Agent": "geolook-registry-uploader/1",
            }
            body: BinaryIO | bytes | None = None
            body_stream: BinaryIO | None = None
            if body_path is not None:
                body_stream = body_path.open("rb")
                body = body_stream
                headers["Content-Length"] = str(body_path.stat().st_size)
            elif body_bytes is not None:
                body = body_bytes
                headers["Content-Length"] = str(len(body_bytes))
            if content_type:
                headers["Content-Type"] = content_type

            connection, path = self._connection(url)
            try:
                connection.request(method, path, body=body, headers=headers)
                response = connection.getresponse()
                if response_path is not None and response.status == 200:
                    with response_path.open("wb") as output:
                        shutil.copyfileobj(response, output, length=1024 * 1024)
                    payload = b""
                else:
                    payload = response.read()
                response_headers = {key.lower(): value for key, value in response.getheaders()}
            finally:
                if body_stream is not None:
                    body_stream.close()
                connection.close()

            if response.status == 401 and attempt == 0:
                challenge = response_headers.get("www-authenticate", "")
                self._fetch_bearer_token(challenge)
                continue
            if response.status not in expected:
                detail = payload.decode("utf-8", errors="replace")[:500]
                raise RegistryError(f"{method} {url} 返回 HTTP {response.status}: {detail}")
            return response.status, response_headers, payload

        raise RegistryError(f"{method} {url} 认证失败")

    def blob_url(self, digest: str) -> str:
        repository = quote(self.repository, safe="/")
        return f"{self.base}/v2/{repository}/blobs/{digest}"

    def upload_blob(self, path: Path, digest: str) -> None:
        status, _, _ = self.request("HEAD", self.blob_url(digest), {200, 404})
        if status == 200:
            print(f"复用 blob {digest}", file=sys.stderr)
            return

        repository = quote(self.repository, safe="/")
        _, headers, _ = self.request(
            "POST",
            f"{self.base}/v2/{repository}/blobs/uploads/",
            {202},
            body_bytes=b"",
        )
        location = headers.get("location")
        if not location:
            raise RegistryError("Registry blob upload 响应缺少 Location")
        upload_url = urljoin(f"{self.base}/", location)
        parsed = urlsplit(upload_url)
        query = parse_qsl(parsed.query, keep_blank_values=True)
        query.append(("digest", digest))
        upload_url = urlunsplit((parsed.scheme, parsed.netloc, parsed.path, urlencode(query), parsed.fragment))
        _, headers, _ = self.request(
            "PUT",
            upload_url,
            {201},
            body_path=path,
            content_type="application/octet-stream",
        )
        returned_digest = headers.get("docker-content-digest")
        if returned_digest and returned_digest != digest:
            raise RegistryError(f"Registry 返回的 blob digest 不一致: {returned_digest}")
        print(f"上传 blob {digest}", file=sys.stderr)

    def upload_manifest(self, manifest: bytes, digest: str) -> None:
        repository = quote(self.repository, safe="/")
        url = f"{self.base}/v2/{repository}/manifests/{digest}"
        _, headers, _ = self.request(
            "PUT",
            url,
            {201},
            body_bytes=manifest,
            content_type=MANIFEST_MEDIA_TYPE,
        )
        returned_digest = headers.get("docker-content-digest")
        if returned_digest and returned_digest != digest:
            raise RegistryError(f"Registry 返回的 manifest digest 不一致: {returned_digest}")

    def verify_image(self, manifest: bytes, digest: str, directory: Path) -> None:
        """Read back every published byte, independently of Docker's layer cache."""
        repository = quote(self.repository, safe="/")
        _, _, remote_manifest = self.request(
            "GET", f"{self.base}/v2/{repository}/manifests/{digest}", {200},
        )
        if remote_manifest != manifest:
            raise RegistryError("Registry 回读 manifest 与本地内容不一致")
        data = json.loads(manifest)
        # Use one reusable file so read-back verification does not duplicate the
        # whole image on disk or hold large blobs in memory.
        with tempfile.TemporaryDirectory(prefix="verify-", dir=directory) as temporary:
            path = Path(temporary) / "blob"
            verified: set[str] = set()
            for descriptor in [data["config"], *data["layers"]]:
                blob_digest = descriptor["digest"]
                if blob_digest in verified:
                    continue
                self.request("GET", self.blob_url(blob_digest), {200}, response_path=path)
                if sha256_file(path) != (blob_digest, descriptor["size"]):
                    raise RegistryError(f"Registry 回读 blob 摘要或长度不一致: {blob_digest}")
                verified.add(blob_digest)
        print(f"Registry 全部内容回读校验通过: {digest}", file=sys.stderr)


def prepare_image(
    archive: Path,
    source_tag: str,
    temporary_directory: Path,
    expected_architecture: str | None = None,
) -> tuple[list[tuple[Path, str]], bytes, str]:
    with tarfile.open(archive, mode="r:*") as saved_image:
        manifest_stream = saved_image.extractfile("manifest.json")
        if manifest_stream is None:
            raise ValueError("docker save 归档缺少 manifest.json")
        entries = json.load(manifest_stream)
        if not isinstance(entries, list) or any(not isinstance(entry, dict) for entry in entries):
            raise ValueError("docker save manifest.json 必须为对象数组")
        matching = [entry for entry in entries if source_tag in (entry.get("RepoTags") or [])]
        if len(matching) != 1:
            raise ValueError(f"docker save 归档中无法唯一定位标签 {source_tag}")
        entry = matching[0]

        config_name = entry.get("Config")
        layers = entry.get("Layers")
        if not isinstance(config_name, str) or not isinstance(layers, list) or not layers:
            raise ValueError("docker save manifest 缺少 Config 或 Layers")

        config_stream = saved_image.extractfile(config_name)
        if config_stream is None:
            raise ValueError(f"docker save 归档缺少配置 {config_name}")
        config_bytes = config_stream.read()
        config = json.loads(config_bytes)
        if not isinstance(config, dict):
            raise ValueError("docker save 配置必须为对象")
        if expected_architecture and config.get("architecture") != expected_architecture:
            raise ValueError(
                f"镜像架构为 {config.get('architecture')!r}，期望 {expected_architecture!r}"
            )
        if config.get("os") != "linux":
            raise ValueError(f"镜像操作系统为 {config.get('os')!r}，期望 'linux'")
        rootfs = config.get("rootfs")
        if not isinstance(rootfs, dict) or rootfs.get("type") != "layers":
            raise ValueError("镜像配置缺少有效 rootfs.layers")
        diff_ids = rootfs.get("diff_ids")
        if not isinstance(diff_ids, list) or len(diff_ids) != len(layers):
            raise ValueError("镜像配置 DiffID 数量与 layer 数量不一致")
        if any(not isinstance(value, str) or not DIGEST_RE.fullmatch(value) for value in diff_ids):
            raise ValueError("镜像配置包含无效 DiffID")
        config_path = temporary_directory / "config.json"
        config_digest, config_size = write_bytes(config_path, config_bytes)
        blobs: list[tuple[Path, str]] = [(config_path, config_digest)]

        layer_descriptors: list[dict[str, object]] = []
        for index, layer_name in enumerate(layers):
            if not isinstance(layer_name, str):
                raise ValueError("docker save manifest 包含无效 layer 路径")
            layer_stream = saved_image.extractfile(layer_name)
            if layer_stream is None:
                raise ValueError(f"docker save 归档缺少 layer {layer_name}")
            layer_path = temporary_directory / f"layer-{index}.tar.gz"
            try:
                layer_digest, layer_size = compress_layer(layer_stream, layer_path, diff_ids[index])
            except (OSError, EOFError, ValueError, tarfile.TarError, zlib.error) as error:
                raise ValueError(f"layer {index} ({layer_name}) 校验失败: {error}") from error
            blobs.append((layer_path, layer_digest))
            layer_descriptors.append(
                {"mediaType": LAYER_MEDIA_TYPE, "size": layer_size, "digest": layer_digest}
            )

    manifest = {
        "schemaVersion": 2,
        "mediaType": MANIFEST_MEDIA_TYPE,
        "config": {"mediaType": CONFIG_MEDIA_TYPE, "size": config_size, "digest": config_digest},
        "layers": layer_descriptors,
    }
    manifest_bytes = json.dumps(manifest, separators=(",", ":"), sort_keys=True).encode()
    manifest_digest = f"sha256:{hashlib.sha256(manifest_bytes).hexdigest()}"
    return blobs, manifest_bytes, manifest_digest


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--archive", type=Path, required=True, help="docker image save 生成的 tar 归档")
    parser.add_argument("--registry", required=True, help="Registry 主机名，默认使用 HTTPS")
    parser.add_argument("--repository", required=True, help="Registry 内的镜像仓库路径")
    parser.add_argument("--source-tag", required=True, help="归档内唯一的本地镜像标签")
    parser.add_argument(
        "--expected-architecture",
        choices=("amd64", "arm64"),
        help="校验归档中镜像配置声明的架构",
    )
    parser.add_argument("--dry-run", action="store_true", help="只生成并校验 manifest，不访问 Registry")
    parser.add_argument("--verify", action="store_true", help="上传后回读所有 blob 和 manifest 校验摘要及长度")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    if not args.archive.is_file():
        raise ValueError(f"镜像归档不存在: {args.archive}")

    with tempfile.TemporaryDirectory(prefix="digest-image-") as temporary_directory:
        blobs, manifest, manifest_digest = prepare_image(
            args.archive,
            args.source_tag,
            Path(temporary_directory),
            args.expected_architecture,
        )
        if not args.dry_run:
            username = os.environ.get("REGISTRY_USERNAME", "")
            password = os.environ.get("REGISTRY_TOKEN", "")
            if not username or not password:
                raise ValueError("REGISTRY_USERNAME 和 REGISTRY_TOKEN 必须设置")
            registry = RegistryClient(args.registry, args.repository, username, password)
            for path, digest in blobs:
                registry.upload_blob(path, digest)
            registry.upload_manifest(manifest, manifest_digest)
            if args.verify:
                registry.verify_image(manifest, manifest_digest, Path(temporary_directory))
            print(f"上传未打标签的 manifest {manifest_digest}", file=sys.stderr)

    print(manifest_digest)
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except (OSError, ValueError, RegistryError, json.JSONDecodeError, tarfile.TarError) as error:
        print(f"错误: {error}", file=sys.stderr)
        raise SystemExit(1)
