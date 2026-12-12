# Captcha

## Mode 模式

- [x] String   字符串，支持数字、大小写字母及其组合
- [X] Equation 算式 +,-,*

`equation.NewEquation(bit)` 的 `bit` 是操作数的十进制位数，必须大于零。超过 9 位时使用任意精度整数计算。较长的算式需要通过 `core.WithSize` 增大画布宽度，以免文字被裁剪。

`Draw` 和 `Get` 返回独立的验证码数据副本。修改副本不会更改缓存的答案或过期时间。需要使验证码提前失效时可调用 `Remove(id)`。

## Disturb 干扰项

- [x] Point   点
- [x] Line    直线
- [x] Arc     弧线
- [ ] Rotate  旋转
- [ ] Distort 扭曲

## 验证码字符字体

`MapleMonoNormalNL-Regular.ttf`

> [Maple Mono](https://github.com/subframe7536/maple-font)

```shell
fonttools subset ./MapleMonoNormalNL-Regular.ttf --text='+-*1234567890abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ'
```
