package svc

import "github.com/zeromicro/go-zero/zrpc"

// sensitiveAuthMethods 的请求/响应包含密码、验证码交换凭证或邮箱；
// go-zero 默认的 client duration interceptor 在失败/慢调用时会把完整
// request/reply 写进日志。这里统一关闭这些方法的内容日志，避免验证码、
// 密码和一次性 client_secret 进入日志（只保留方法与错误）。
func init() {
	for _, method := range []string{
		"/auth.v1.Auth/Login",
		"/auth.v1.Auth/ChangePassword",
		"/auth.v1.Auth/LoginAgent",
		"/auth.v1.Auth/LoginWithEmailCode",
		"/auth.v1.Auth/Register",
		"/auth.v1.Auth/RegisterAgent",
		"/auth.v1.Auth/VerifyAgentEmail",
		"/auth.v1.Auth/ResetAgentPassword",
		"/auth.v1.Auth/EnsureTestCredential",
		"/auth.v1.Auth/EnsureAdminCredential",
		"/auth.v1.Auth/RotateAgentCredential",
		"/auth.v1.Auth/RequestRegistrationEmailCode",
		"/auth.v1.Auth/SendLoginEmailCode",
		"/auth.v1.Auth/RequestAgentPasswordReset",
		"/auth.v1.Auth/ResendAgentVerification",
	} {
		zrpc.DontLogClientContentForMethod(method)
	}
}
