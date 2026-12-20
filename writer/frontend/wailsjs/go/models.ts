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
	
	    static createFrom(source: any = {}) {
	        return new Latest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.build = source["build"];
	        this.name = source["name"];
	        this.size = source["size"];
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

