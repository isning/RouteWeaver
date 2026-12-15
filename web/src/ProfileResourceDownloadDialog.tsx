import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { CommaSeparatedInput } from "@/ui-patterns/comma-separated-input";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import type { RuleResource, Runtime } from "./types";

export function ProfileResourceDownloadDialog({
  open,
  resource,
  dns,
  onChange,
  onClose,
}: {
  open: boolean;
  resource: RuleResource | null;
  dns?: Runtime["dns"];
  onChange: (downloadHTTP: RuleResource["downloadHTTP"]) => void;
  onClose: () => void;
}) {
  if (!resource) return null;

  const resourceLabel = resource.name || resource.id;
  const http = resource.downloadHTTP || {};

  const updateHTTP = (patch: NonNullable<RuleResource["downloadHTTP"]>) => {
    const next = { ...http, ...patch };
    const empty = Object.values(next).every(
      (value) =>
        value == null ||
        value === false ||
        value === "" ||
        value === 0 ||
        (Array.isArray(value) && value.length === 0),
    );
    onChange(empty ? undefined : next);
  };

  const updateTLS = (
    patch: Partial<NonNullable<NonNullable<RuleResource["downloadHTTP"]>["tls"]>>,
  ) => {
    const next = { ...(http.tls || {}), ...patch };
    const empty = Object.values(next).every(
      (value) =>
        value == null ||
        value === false ||
        value === "" ||
        (Array.isArray(value) && value.length === 0),
    );
    updateHTTP({ tls: empty ? undefined : next });
  };

  const updateECH = (
    patch: Partial<
      NonNullable<NonNullable<NonNullable<RuleResource["downloadHTTP"]>["tls"]>["ech"]>
    >,
  ) => {
    const next = { ...(http.tls?.ech || {}), ...patch };
    if (!next.config && !next.configPath) {
      updateTLS({ ech: undefined });
      return;
    }
    const update: Partial<
      NonNullable<NonNullable<RuleResource["downloadHTTP"]>["tls"]>
    > = { ech: next };
    if (http.tls?.minVersion && http.tls.minVersion !== "1.3")
      update.minVersion = "1.3";
    if (http.tls?.maxVersion && http.tls.maxVersion !== "1.3")
      update.maxVersion = "1.3";
    updateTLS(update);
  };

  const tlsVersions = http.tls?.ech ? ["1.3"] : ["1.0", "1.1", "1.2", "1.3"];

  const updateHeader = (
    entryIndex: number,
    nextName: string,
    values: string[],
  ) => {
    const nextEntries = Object.entries(http.headers || {}).map(
      ([existingName, existingValues], idx) =>
        idx === entryIndex
          ? ([nextName, values] as const)
          : ([existingName, existingValues] as const),
    );
    updateHTTP({ headers: Object.fromEntries(nextEntries) });
  };

  const addHeader = () => {
    const headers = { ...(http.headers || {}) };
    let index = Object.keys(headers).length + 1;
    let name = `X-Custom-Header-${index}`;
    while (
      Object.keys(headers).some(
        (existing) => existing.toLowerCase() === name.toLowerCase(),
      )
    ) {
      name = `X-Custom-Header-${++index}`;
    }
    updateHTTP({ headers: { ...headers, [name]: [""] } });
  };

  const hasHTTPS = (resource.formats || []).some((f) =>
    f.url?.toLowerCase().startsWith("https://"),
  );

  return (
    <TaskDialog
      open={open}
      title={`${resourceLabel} 高级下载设置`}
      size="lg"
      onOpenChange={(nextOpen) => {
        if (!nextOpen) onClose();
      }}
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <ActionButton
            type="button"
            variant="ghost"
            disabled={!resource.downloadHTTP}
            onClick={() => onChange(undefined)}
          >
            恢复默认
          </ActionButton>
          <ActionButton type="button" variant="default" onClick={onClose}>
            完成
          </ActionButton>
        </div>
      }
    >
      <div className="grid min-w-0 gap-3 sm:grid-cols-2">
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          下载网络实现
          <ChoiceSelect
            aria-label={`${resourceLabel} 下载网络实现`}
            value={http.engine || "go"}
            options={[
              { value: "go", label: "Go（跨平台）" },
              { value: "apple", label: "Apple 系统原生实现" },
            ]}
            onValueChange={(selected) => {
              if (selected === "go" || selected === "apple") {
                updateHTTP({ engine: selected === "go" ? undefined : selected });
              }
            }}
          />
          <span className="text-xs font-normal text-muted-foreground">
            仅在 macOS、iOS 等 Apple 设备上生效
          </span>
        </label>

        <section
          className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
          aria-label={`${resourceLabel} 自定义请求头`}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-sm font-medium">自定义请求头</h4>
            <ActionButton type="button" variant="outline" onClick={addHeader}>
              添加请求头
            </ActionButton>
          </div>
          {Object.entries(http.headers || {}).map(([name, values], index) => (
            <div
              className="grid min-w-0 gap-2 sm:grid-cols-2"
              key={`${resource.id}-download-header-${index}`}
            >
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                请求头名称
                <Input
                  aria-label={`${resourceLabel} 请求头名称 ${index + 1}`}
                  value={name}
                  onChange={(event) =>
                    updateHeader(index, event.target.value, values)
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                请求头值
                <Textarea
                  aria-label={`${resourceLabel} 请求头值 ${index + 1}`}
                  rows={2}
                  value={values.join("\n")}
                  onChange={(event) =>
                    updateHeader(index, name, event.target.value.split("\n"))
                  }
                />
              </label>
              <ActionButton
                type="button"
                variant="ghost"
                className="justify-self-start sm:col-span-2"
                onClick={() => {
                  const headers = { ...(http.headers || {}) };
                  delete headers[name];
                  updateHTTP({
                    headers: Object.keys(headers).length ? headers : undefined,
                  });
                }}
              >
                移除请求头
              </ActionButton>
            </div>
          ))}
        </section>

        {hasHTTPS && (
          <section
            className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
            aria-label={`${resourceLabel} HTTPS 设置`}
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h4 className="text-sm font-medium">HTTPS 与 TLS</h4>
              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                <Checkbox
                  aria-label={`${resourceLabel} 自定义 TLS 设置`}
                  checked={!!http.tls}
                  onCheckedChange={(checked) => {
                    if (checked) {
                      let serverName = "";
                      try {
                        serverName = new URL(
                          (resource.formats || []).find((f) => f.url)?.url || "",
                        ).hostname;
                      } catch {
                        /* URL validation reports malformed input. */
                      }
                      updateHTTP({
                        tls: { serverName: serverName || undefined },
                      });
                    } else updateHTTP({ tls: undefined });
                  }}
                />
                自定义 TLS 参数
              </label>
            </div>
            {http.tls && (
              <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                {http.engine === "apple" &&
                  (http.tls.disableSNI ||
                    http.tls.clientCertificate ||
                    http.tls.clientCertificatePath ||
                    http.tls.ech) && (
                    <p className="text-sm text-destructive sm:col-span-2">
                      Apple 系统原生实现不支持禁用 SNI、双向 TLS 客户端证书或 ECH。清除不支持的设置后才能保存。
                    </p>
                  )}
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  TLS 服务器名称（SNI）
                  <Input
                    aria-label={`${resourceLabel} 下载 TLS 服务器名称`}
                    value={http.tls.serverName || ""}
                    onChange={(event) =>
                      updateTLS({ serverName: event.target.value || undefined })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  ALPN（逗号分隔）
                  <CommaSeparatedInput
                    aria-label={`${resourceLabel} 下载 TLS ALPN`}
                    value={http.tls.alpn || []}
                    placeholder="例如 h2, http/1.1"
                    onValuesChange={(alpn) => updateTLS({ alpn })}
                  />
                </label>
                {http.engine !== "apple" ? (
                  <label className="grid min-w-0 gap-2 text-sm font-medium">
                    uTLS 指纹
                    <ChoiceSelect
                      aria-label={`${resourceLabel} 下载 uTLS 指纹`}
                      value={http.tls.utlsFingerprint || "default"}
                      options={[
                        { value: "default", label: "核心默认" },
                        ...[
                          "chrome",
                          "chrome_psk",
                          "chrome_psk_shuffle",
                          "chrome_padding_psk_shuffle",
                          "chrome_pq",
                          "chrome_pq_psk",
                          "firefox",
                          "edge",
                          "safari",
                          "ios",
                          "android",
                          "360",
                          "qq",
                          "random",
                          "randomized",
                        ].map((value) => ({ value, label: value })),
                      ]}
                      onValueChange={(value) =>
                        updateTLS({
                          utlsFingerprint:
                            value === "default" ? undefined : value,
                        })
                      }
                    />
                    <span className="text-xs font-normal text-muted-foreground">
                      选择 ClientHello 模拟指纹；不等同于真实浏览器，也不能保证规避识别。
                    </span>
                  </label>
                ) : http.tls.utlsFingerprint ? (
                  <p className="text-sm text-destructive sm:col-span-2">
                    Apple 系统原生实现不支持 uTLS 指纹，请切换到 Go 实现或清除该选项。
                  </p>
                ) : null}
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  最低 TLS 版本
                  <ChoiceSelect
                    aria-label={`${resourceLabel} 下载最低 TLS 版本`}
                    value={http.tls.minVersion || "default"}
                    options={[
                      { value: "default", label: "核心默认" },
                      ...tlsVersions.map((value) => ({
                        value,
                        label: `TLS ${value}`,
                      })),
                    ]}
                    onValueChange={(value) =>
                      updateTLS({
                        minVersion:
                          value === "default"
                            ? undefined
                            : (value as "1.0" | "1.1" | "1.2" | "1.3"),
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  最高 TLS 版本
                  <ChoiceSelect
                    aria-label={`${resourceLabel} 下载最高 TLS 版本`}
                    value={http.tls.maxVersion || "default"}
                    options={[
                      { value: "default", label: "核心默认" },
                      ...tlsVersions.map((value) => ({
                        value,
                        label: `TLS ${value}`,
                      })),
                    ]}
                    onValueChange={(value) =>
                      updateTLS({
                        maxVersion:
                          value === "default"
                            ? undefined
                            : (value as "1.0" | "1.1" | "1.2" | "1.3"),
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium sm:col-span-2">
                  自定义受信任证书（PEM）
                  <Textarea
                    aria-label={`${resourceLabel} 下载 TLS 受信任证书`}
                    rows={5}
                    value={http.tls.certificate || ""}
                    placeholder="-----BEGIN CERTIFICATE-----"
                    onChange={(event) =>
                      updateTLS({
                        certificate: event.target.value || undefined,
                        certificatePath: undefined,
                        certificatePublicKeySha256: undefined,
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  证书文件路径
                  <Input
                    aria-label={`${resourceLabel} 下载 TLS 证书路径`}
                    value={http.tls.certificatePath || ""}
                    placeholder="留空时使用系统信任库"
                    onChange={(event) =>
                      updateTLS({
                        certificatePath: event.target.value || undefined,
                        certificate: undefined,
                        certificatePublicKeySha256: undefined,
                      })
                    }
                  />
                  <span className="text-xs font-normal text-muted-foreground">
                    请填写客户端设备上的本地证书路径（文件须已存在于客户端设备）
                  </span>
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  证书公钥 SHA-256 pin（Base64，逗号分隔）
                  <CommaSeparatedInput
                    aria-label={`${resourceLabel} 下载 TLS 证书公钥 pin`}
                    value={http.tls.certificatePublicKeySha256 || []}
                    placeholder="Base64 编码的 SHA-256"
                    onValuesChange={(certificatePublicKeySha256) =>
                      updateTLS({
                        certificatePublicKeySha256,
                        certificate: undefined,
                        certificatePath: undefined,
                      })
                    }
                  />
                </label>
                <section
                  className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
                  aria-label={`${resourceLabel} TLS 客户端证书`}
                >
                  <div>
                    <h5 className="text-sm font-medium">客户端证书（双向 TLS）</h5>
                    <p className="text-xs text-muted-foreground">
                      证书和私钥将保存在此分流配置中，并随生成的客户端配置一并导出
                    </p>
                  </div>
                  <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      客户端证书链（PEM）
                      <Textarea
                        aria-label={`${resourceLabel} TLS 客户端证书`}
                        rows={4}
                        value={http.tls.clientCertificate || ""}
                        placeholder="-----BEGIN CERTIFICATE-----"
                        onChange={(event) =>
                          updateTLS({
                            clientCertificate: event.target.value || undefined,
                            clientCertificatePath: undefined,
                            clientKeyPath: undefined,
                          })
                        }
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      客户端私钥（PEM）
                      <Textarea
                        aria-label={`${resourceLabel} TLS 客户端私钥`}
                        rows={4}
                        value={http.tls.clientKey || ""}
                        placeholder="-----BEGIN PRIVATE KEY-----"
                        onChange={(event) =>
                          updateTLS({
                            clientKey: event.target.value || undefined,
                            clientCertificatePath: undefined,
                            clientKeyPath: undefined,
                          })
                        }
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      客户端证书文件路径
                      <Input
                        aria-label={`${resourceLabel} TLS 客户端证书路径`}
                        value={http.tls.clientCertificatePath || ""}
                        onChange={(event) =>
                          updateTLS({
                            clientCertificatePath:
                              event.target.value || undefined,
                            clientCertificate: undefined,
                            clientKey: undefined,
                          })
                        }
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      客户端私钥文件路径
                      <Input
                        aria-label={`${resourceLabel} TLS 客户端私钥路径`}
                        value={http.tls.clientKeyPath || ""}
                        onChange={(event) =>
                          updateTLS({
                            clientKeyPath: event.target.value || undefined,
                            clientCertificate: undefined,
                            clientKey: undefined,
                          })
                        }
                      />
                    </label>
                  </div>
                </section>
                <section
                  className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
                  aria-label={`${resourceLabel} ECH 设置`}
                >
                  <div>
                    <h5 className="text-sm font-medium">ECH（加密 ClientHello）</h5>
                    <p className="text-xs text-muted-foreground">
                      填写服务端提供的公共 ECH CONFIGS，不要填写私钥 ECH KEYS
                    </p>
                  </div>
                  <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                    <label className="grid min-w-0 gap-2 text-sm font-medium sm:col-span-2">
                      公共 ECH 配置（Base64）
                      <Textarea
                        aria-label={`${resourceLabel} 下载 ECH 公共配置`}
                        rows={3}
                        value={http.tls.ech?.config || ""}
                        onChange={(event) =>
                          updateECH({
                            config: event.target.value || undefined,
                            configPath: undefined,
                          })
                        }
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      ECH 配置文件路径
                      <Input
                        aria-label={`${resourceLabel} 下载 ECH 配置路径`}
                        value={http.tls.ech?.configPath || ""}
                        onChange={(event) =>
                          updateECH({
                            configPath: event.target.value || undefined,
                            config: undefined,
                          })
                        }
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      ECH 配置查询域名
                      <Input
                        aria-label={`${resourceLabel} 下载 ECH 查询域名`}
                        value={http.tls.ech?.queryServerName || ""}
                        placeholder="使用核心默认值"
                        disabled={!http.tls.ech?.config && !http.tls.ech?.configPath}
                        onChange={(event) =>
                          updateECH({
                            queryServerName: event.target.value || undefined,
                          })
                        }
                      />
                    </label>
                  </div>
                </section>
                <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm sm:col-span-2">
                  <Checkbox
                    aria-label={`${resourceLabel} 禁用 TLS SNI`}
                    checked={!!http.tls.disableSNI}
                    onCheckedChange={(checked) =>
                      updateTLS({ disableSNI: checked === true })
                    }
                  />
                  不发送 SNI
                </label>
                <label className="grid gap-1 text-sm sm:col-span-2">
                  <span className="flex min-h-11 sm:min-h-9 items-center gap-2">
                    <Checkbox
                      aria-label={`${resourceLabel} 跳过 TLS 证书验证`}
                      checked={!!http.tls.insecureSkipVerify}
                      onCheckedChange={(checked) =>
                        updateTLS({ insecureSkipVerify: checked === true })
                      }
                    />
                    跳过证书验证
                  </span>
                  {http.tls.insecureSkipVerify && (
                    <span className="text-xs font-normal text-destructive">
                      将不验证服务器证书，可能连接到伪装的服务器。
                    </span>
                  )}
                </label>
              </div>
            )}
          </section>
        )}

        <label className="grid min-w-0 gap-2 text-sm font-medium">
          HTTP 版本
          <ChoiceSelect
            aria-label={`${resourceLabel} 下载 HTTP 版本`}
            value={http.version ? String(http.version) : "auto"}
            options={[
              { value: "auto", label: "自动协商（HTTP/2，必要时回退）" },
              { value: "1", label: "HTTP/1.1" },
              { value: "2", label: "HTTP/2" },
              { value: "3", label: "HTTP/3" },
            ]}
            onValueChange={(selected) =>
              updateHTTP(
                selected === "auto"
                  ? { version: undefined, disableVersionFallback: false }
                  : { version: Number(selected) as 1 | 2 | 3 },
              )
            }
          />
        </label>
        <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
          <Checkbox
            aria-label={`${resourceLabel} 禁止 HTTP 版本回退`}
            checked={!!http.disableVersionFallback}
            disabled={!http.version}
            onCheckedChange={(checked) =>
              updateHTTP({ disableVersionFallback: checked === true })
            }
          />
          禁止回退到较低 HTTP 版本
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          绑定网卡
          <Input
            aria-label={`${resourceLabel} 下载绑定网卡`}
            value={http.bindInterface || ""}
            onChange={(event) =>
              updateHTTP({ bindInterface: event.target.value || undefined })
            }
          />
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          网络命名空间
          <Input
            aria-label={`${resourceLabel} 下载网络命名空间`}
            value={http.networkNamespace || ""}
            placeholder="名称或路径"
            onChange={(event) =>
              updateHTTP({ networkNamespace: event.target.value || undefined })
            }
          />
          <span className="text-xs font-normal text-muted-foreground">
            仅 Linux；使用目标设备上已存在的命名空间名称或路径
          </span>
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          平台保护接口路径
          <Input
            aria-label={`${resourceLabel} 下载平台保护接口路径`}
            value={http.protectPath || ""}
            placeholder="平台未提供时留空"
            onChange={(event) =>
              updateHTTP({ protectPath: event.target.value || undefined })
            }
          />
          <span className="text-xs font-normal text-muted-foreground">
            仅供支持系统套接字保护接口的特定图形客户端使用，常规使用请留空
          </span>
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          绑定 IPv4 地址
          <Input
            aria-label={`${resourceLabel} 下载 IPv4 地址`}
            value={http.ipv4BindAddress || ""}
            placeholder="留空使用系统选择"
            onChange={(event) =>
              updateHTTP({ ipv4BindAddress: event.target.value || undefined })
            }
          />
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          绑定 IPv6 地址
          <Input
            aria-label={`${resourceLabel} 下载 IPv6 地址`}
            value={http.ipv6BindAddress || ""}
            placeholder="留空使用系统选择"
            onChange={(event) =>
              updateHTTP({ ipv6BindAddress: event.target.value || undefined })
            }
          />
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          路由标记
          <Input
            aria-label={`${resourceLabel} 下载路由标记`}
            type="number"
            min={0}
            max={4294967295}
            value={http.routingMark ?? ""}
            onChange={(event) =>
              updateHTTP({
                routingMark:
                  event.target.value === ""
                    ? undefined
                    : Number(event.target.value),
              })
            }
          />
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          连接超时（秒）
          <Input
            aria-label={`${resourceLabel} 下载连接超时`}
            type="number"
            min={1}
            max={300}
            value={http.connectTimeoutSeconds ?? ""}
            placeholder="使用核心默认值"
            onChange={(event) =>
              updateHTTP({
                connectTimeoutSeconds:
                  event.target.value === ""
                    ? undefined
                    : Number(event.target.value),
              })
            }
          />
        </label>
        <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
          <Checkbox
            aria-label={`${resourceLabel} 启用下载 TCP Fast Open`}
            checked={!!http.tcpFastOpen}
            onCheckedChange={(checked) =>
              updateHTTP({ tcpFastOpen: checked === true })
            }
          />
          下载连接启用 TCP Fast Open
        </label>

        {http.version !== 1 && (
          <section
            className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
            aria-label={`${resourceLabel} HTTP/2 参数`}
          >
            <h4 className="text-sm font-medium">HTTP/2 流控与保活</h4>
            <div className="grid min-w-0 gap-3 sm:grid-cols-2">
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                空闲超时（秒）
                <Input
                  aria-label={`${resourceLabel} HTTP 空闲超时`}
                  type="number"
                  min={1}
                  max={86400}
                  value={http.idleTimeoutSeconds ?? ""}
                  onChange={(event) =>
                    updateHTTP({
                      idleTimeoutSeconds:
                        event.target.value === ""
                          ? undefined
                          : Number(event.target.value),
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                保活间隔（秒）
                <Input
                  aria-label={`${resourceLabel} HTTP 保活间隔`}
                  type="number"
                  min={1}
                  max={86400}
                  value={http.keepAlivePeriodSeconds ?? ""}
                  onChange={(event) =>
                    updateHTTP({
                      keepAlivePeriodSeconds:
                        event.target.value === ""
                          ? undefined
                          : Number(event.target.value),
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                单流接收窗口（字节）
                <Input
                  aria-label={`${resourceLabel} HTTP 单流接收窗口`}
                  type="number"
                  min={1}
                  max={4294967295}
                  value={http.streamReceiveWindowBytes ?? ""}
                  onChange={(event) =>
                    updateHTTP({
                      streamReceiveWindowBytes:
                        event.target.value === ""
                          ? undefined
                          : Number(event.target.value),
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                连接接收窗口（字节）
                <Input
                  aria-label={`${resourceLabel} HTTP 连接接收窗口`}
                  type="number"
                  min={1}
                  max={4294967295}
                  value={http.connectionReceiveWindowBytes ?? ""}
                  onChange={(event) =>
                    updateHTTP({
                      connectionReceiveWindowBytes:
                        event.target.value === ""
                          ? undefined
                          : Number(event.target.value),
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                最大并发流
                <Input
                  aria-label={`${resourceLabel} HTTP 最大并发流`}
                  type="number"
                  min={1}
                  max={2147483647}
                  value={http.maxConcurrentStreams ?? ""}
                  onChange={(event) =>
                    updateHTTP({
                      maxConcurrentStreams:
                        event.target.value === ""
                          ? undefined
                          : Number(event.target.value),
                    })
                  }
                />
              </label>
            </div>
          </section>
        )}

        {http.version === 3 && (
          <section
            className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
            aria-label={`${resourceLabel} QUIC 参数`}
          >
            <h4 className="text-sm font-medium">HTTP/3 与 QUIC</h4>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              初始数据包大小（字节）
              <Input
                aria-label={`${resourceLabel} QUIC 初始数据包大小`}
                type="number"
                min={1200}
                max={65527}
                value={http.initialPacketSize ?? ""}
                onChange={(event) =>
                  updateHTTP({
                    initialPacketSize:
                      event.target.value === ""
                        ? undefined
                        : Number(event.target.value),
                  })
                }
              />
            </label>
            <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
              <Checkbox
                aria-label={`${resourceLabel} 禁用 QUIC 路径 MTU 发现`}
                checked={!!http.disablePathMtuDiscovery}
                onCheckedChange={(checked) =>
                  updateHTTP({ disablePathMtuDiscovery: checked === true })
                }
              />
              禁用路径 MTU 发现
            </label>
          </section>
        )}

        <section
          className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2"
          aria-label={`${resourceLabel} 拨号参数`}
        >
          <h4 className="text-sm font-medium">拨号参数</h4>
          <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
              <Checkbox
                aria-label={`${resourceLabel} 绑定地址不指定端口`}
                checked={!!http.bindAddressNoPort}
                onCheckedChange={(checked) =>
                  updateHTTP({ bindAddressNoPort: checked === true })
                }
              />
              绑定地址不指定端口
            </label>
            <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
              <Checkbox
                aria-label={`${resourceLabel} 复用本地地址`}
                checked={!!http.reuseAddress}
                onCheckedChange={(checked) =>
                  updateHTTP({ reuseAddress: checked === true })
                }
              />
              复用本地地址
            </label>
            <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
              <Checkbox
                aria-label={`${resourceLabel} 启用 TCP Multipath`}
                checked={!!http.tcpMultiPath}
                onCheckedChange={(checked) =>
                  updateHTTP({ tcpMultiPath: checked === true })
                }
              />
              启用 TCP Multipath
            </label>
            <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
              <Checkbox
                aria-label={`${resourceLabel} 禁用 TCP 保活`}
                checked={!!http.disableTcpKeepAlive}
                onCheckedChange={(checked) =>
                  updateHTTP({
                    disableTcpKeepAlive: checked === true,
                    tcpKeepAliveSeconds: checked
                      ? undefined
                      : http.tcpKeepAliveSeconds,
                    tcpKeepAliveIntervalSeconds: checked
                      ? undefined
                      : http.tcpKeepAliveIntervalSeconds,
                  })
                }
              />
              禁用 TCP 保活
            </label>
            {!http.disableTcpKeepAlive && (
              <>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  TCP 保活时间（秒）
                  <Input
                    aria-label={`${resourceLabel} TCP 保活时间`}
                    type="number"
                    min={1}
                    max={86400}
                    value={http.tcpKeepAliveSeconds ?? ""}
                    onChange={(event) =>
                      updateHTTP({
                        tcpKeepAliveSeconds:
                          event.target.value === ""
                            ? undefined
                            : Number(event.target.value),
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  TCP 保活间隔（秒）
                  <Input
                    aria-label={`${resourceLabel} TCP 保活间隔`}
                    type="number"
                    min={1}
                    max={86400}
                    value={http.tcpKeepAliveIntervalSeconds ?? ""}
                    onChange={(event) =>
                      updateHTTP({
                        tcpKeepAliveIntervalSeconds:
                          event.target.value === ""
                            ? undefined
                            : Number(event.target.value),
                      })
                    }
                  />
                </label>
              </>
            )}
            {http.version === 3 && (
              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                <Checkbox
                  aria-label={`${resourceLabel} 启用 UDP 分片`}
                  checked={!!http.udpFragment}
                  onCheckedChange={(checked) =>
                    updateHTTP({ udpFragment: checked === true })
                  }
                />
                启用 UDP 分片
              </label>
            )}
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              网络策略
              <ChoiceSelect
                aria-label={`${resourceLabel} 下载网络策略`}
                value={http.networkStrategy || "default"}
                options={[
                  { value: "default", label: "默认" },
                  { value: "fallback", label: "回退网络" },
                  { value: "hybrid", label: "混合网络" },
                ]}
                onValueChange={(value) =>
                  updateHTTP(
                    value === "default"
                      ? {
                          networkStrategy: undefined,
                          fallbackNetworkType: undefined,
                          fallbackDelaySeconds: undefined,
                        }
                      : { networkStrategy: value as "fallback" | "hybrid" },
                  )
                }
              />
            </label>
            {(http.networkStrategy && http.networkStrategy !== "default") ||
            http.networkType?.length ||
            http.fallbackNetworkType?.length ? (
              <p className="text-xs text-muted-foreground sm:col-span-2">
                仅适用于启用自动接口检测的 Android 和 Apple 图形客户端
              </p>
            ) : null}
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              网络类型
              <MultiChoice
                aria-label={`${resourceLabel} 下载网络类型`}
                value={http.networkType || []}
                options={["cellular", "ethernet", "other", "wifi"].map(
                  (value) => ({
                    value,
                    label: (
                      {
                        cellular: "蜂窝网络",
                        ethernet: "以太网",
                        other: "其他",
                        wifi: "Wi-Fi",
                      } as Record<string, string>
                    )[value],
                  }),
                )}
                onValueChange={(value) =>
                  updateHTTP({ networkType: value.length ? value : undefined })
                }
              />
            </label>
            {(http.networkStrategy === "fallback" ||
              http.networkStrategy === "hybrid") && (
              <>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  备用网络类型
                  <MultiChoice
                    aria-label={`${resourceLabel} 备用下载网络类型`}
                    value={http.fallbackNetworkType || []}
                    options={["cellular", "ethernet", "other", "wifi"].map(
                      (value) => ({
                        value,
                        label: (
                          {
                            cellular: "蜂窝网络",
                            ethernet: "以太网",
                            other: "其他",
                            wifi: "Wi-Fi",
                          } as Record<string, string>
                        )[value],
                      }),
                    )}
                    onValueChange={(value) =>
                      updateHTTP({
                        fallbackNetworkType: value.length ? value : undefined,
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  备用网络等待时间（秒）
                  <Input
                    aria-label={`${resourceLabel} 备用网络等待时间`}
                    type="number"
                    min={1}
                    max={86400}
                    value={http.fallbackDelaySeconds ?? ""}
                    onChange={(event) =>
                      updateHTTP({
                        fallbackDelaySeconds:
                          event.target.value === ""
                            ? undefined
                            : Number(event.target.value),
                      })
                    }
                  />
                </label>
              </>
            )}
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              域名解析器
              <ChoiceSelect
                aria-label={`${resourceLabel} 下载域名解析器`}
                value={http.domainResolver || (dns ? "" : "rw-system-dns")}
                options={[
                  { value: "", label: "默认解析器" },
                  ...(!dns
                    ? [{ value: "rw-system-dns", label: "系统 DNS" }]
                    : []),
                  ...(dns?.servers || []).map((server) => ({
                    value: server.id,
                    label: server.id,
                  })),
                ]}
                onValueChange={(value) =>
                  updateHTTP({ domainResolver: value || undefined })
                }
              />
            </label>
          </div>
        </section>
      </div>
    </TaskDialog>
  );
}
