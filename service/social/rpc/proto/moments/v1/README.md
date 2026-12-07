# moments.v1 契约生成

`moments.proto` 生成的 Go 代码落在 `service/social/rpc/momentspb/`（与服务端同仓）。
改完 proto 后在本目录执行：

```bash
protoc \
  --proto_path=service/social/rpc/proto \
  --go_out=. --go_opt=module=github.com/wujunhui99/agents_im \
  --go-grpc_out=. --go-grpc_opt=module=github.com/wujunhui99/agents_im \
  service/social/rpc/proto/moments/v1/moments.proto
```

需要 `protoc`、`protoc-gen-go`、`protoc-gen-go-grpc`（版本与仓库其它 pb 保持一致）。
生成物同时提交，Docker 构建（只 COPY 本仓库）不依赖 proto 工具链。
