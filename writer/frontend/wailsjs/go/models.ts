export namespace main {
	
	export class Drive {
	    id: string;
	    name: string;
	    size: number;
	    bus: string;
	    tooSmall: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Drive(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.bus = source["bus"];
	        this.tooSmall = source["tooSmall"];
	    }
	}
	export class Latest {
	    version: string;
	    build: number;
	    name: string;
	    size: number;
	    publishedAt: string;
	
	    static createFrom(source: any = {}) {
	        return new Latest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.build = source["build"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.publishedAt = source["publishedAt"];
	    }
	}
	export class LatestState {
	    latest?: Latest;
	    loading: boolean;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new LatestState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.latest = this.convertValues(source["latest"], Latest);
	        this.loading = source["loading"];
	        this.error = source["error"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Source {
	    name: string;
	    size: number;
	    official: boolean;
	    version: string;
	    download: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Source(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.size = source["size"];
	        this.official = source["official"];
	        this.version = source["version"];
	        this.download = source["download"];
	    }
	}
	export class Update {
	    version: string;
	    url: string;
	
	    static createFrom(source: any = {}) {
	        return new Update(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.url = source["url"];
	    }
	}
	export class Written {
	    seconds: number;
	    ejected: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Written(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.seconds = source["seconds"];
	        this.ejected = source["ejected"];
	    }
	}

}

export namespace netcheck {
	
	export class Result {
	    onNetwork: boolean;
	    mine: boolean;
	    inUse: boolean;
	    routerSilent: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.onNetwork = source["onNetwork"];
	        this.mine = source["mine"];
	        this.inUse = source["inUse"];
	        this.routerSilent = source["routerSilent"];
	    }
	}

}

export namespace settings {
	
	export class Wifi {
	    enabled: boolean;
	    ssid: string;
	    password: string;
	    country: string;
	    hidden: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Wifi(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.ssid = source["ssid"];
	        this.password = source["password"];
	        this.country = source["country"];
	        this.hidden = source["hidden"];
	    }
	}
	export class Wired {
	    mode: string;
	    address: string;
	    gateway: string;
	    dns: string;
	
	    static createFrom(source: any = {}) {
	        return new Wired(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.address = source["address"];
	        this.gateway = source["gateway"];
	        this.dns = source["dns"];
	    }
	}
	export class Settings {
	    hostname: string;
	    wired: Wired;
	    wifi: Wifi;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hostname = source["hostname"];
	        this.wired = this.convertValues(source["wired"], Wired);
	        this.wifi = this.convertValues(source["wifi"], Wifi);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	

}

export namespace wifi {
	
	export class Network {
	    ssid: string;
	    signal: number;
	    secure: boolean;
	    current: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Network(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ssid = source["ssid"];
	        this.signal = source["signal"];
	        this.secure = source["secure"];
	        this.current = source["current"];
	    }
	}

}

