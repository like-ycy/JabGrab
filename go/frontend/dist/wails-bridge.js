/* Wails v3 运行时桥接。前端是原生 JS，没有打包步骤，也没有生成 bindings：
   - 通过内置的 /wails/runtime.js（ES module）拿到 window.wails；
   - JabWails.app / JabWails.events 用 Call.ByName 调后端服务、订阅事件并解包 event.data；
   - 共享 update-center.js 仍按 v2 全局调用，这里只把它用到的
     window.go.updatecore.Service 与 window.runtime.BrowserOpenURL / WindowShow
     映射到 v3，共享文件保持一字不改。 */
(function () {
    "use strict";

    // 名称与 `wails3 generate bindings -names` 的产物一致。
    const APP_SERVICE = "main.App";
    const UPDATES_SERVICE = "jabgrab/internal/updatecore.Service";

    const runtimeReady = import("/wails/runtime.js").then((runtime) => {
        if (runtime) window.wails = runtime;
        return runtime || window.wails;
    });
    // 后台加载失败时先记日志，避免未处理的 Promise 拒绝；具体调用会各自报错。
    runtimeReady.catch((err) => {
        console.error("加载 Wails v3 runtime 失败：", err);
    });

    function call(method, args) {
        return runtimeReady.then((runtime) => {
            if (!runtime || !runtime.Call) throw new Error("Wails 运行时尚未加载");
            return runtime.Call.ByName(method, ...args);
        });
    }

    function serviceProxy(prefix) {
        return new Proxy({}, {
            get(_target, method) {
                if (typeof method !== "string") return undefined;
                return (...args) => call(`${prefix}.${method}`, args);
            },
        });
    }

    const app = serviceProxy(APP_SERVICE);
    const updates = serviceProxy(UPDATES_SERVICE);

    const events = {
        on(name, callback) {
            let off = null;
            let disposed = false;
            runtimeReady.then((runtime) => {
                if (disposed || !runtime || !runtime.Events) return;
                // v3 的回调参数是 { name, data, sender }，业务只关心 data。
                off = runtime.Events.On(name, (event) => callback(event ? event.data : undefined));
            }).catch((err) => {
                console.warn(`订阅事件 ${name} 失败：`, err);
            });
            return () => {
                disposed = true;
                if (typeof off === "function") off();
            };
        },
    };

    window.JabWails = {
        app,
        events,
        setWindowBackground(r, g, b, a) {
            runtimeReady.then((runtime) => {
                if (runtime && runtime.Window) runtime.Window.SetBackgroundColour(r, g, b, a);
            }).catch((err) => {
                console.warn("设置窗口背景色失败：", err);
            });
        },
    };

    window.go = {
        ...(window.go || {}),
        updatecore: { ...(window.go?.updatecore || {}), Service: updates },
    };
    window.runtime = {
        ...(window.runtime || {}),
        BrowserOpenURL: (url) => {
            runtimeReady.then((runtime) => runtime?.Browser?.OpenURL(url)).catch((err) => {
                console.warn("打开外部链接失败：", err);
            });
        },
        WindowShow: () => {
            runtimeReady.then((runtime) => runtime?.Window?.Show()).catch((err) => {
                console.warn("显示窗口失败：", err);
            });
        },
    };
})();
