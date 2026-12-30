'use client';
import {SignIn} from './owner';
import {useEffect,useState} from 'react';
import Board, {type PageData} from './board';
import {sessionURL,repositoryURL} from './urls';

// Fragment bookmarks from the 0.2 release arrive only in the browser.
function migrateBookmark(){
 if(location.pathname!='/sessions'||!location.hash)return false;
 let old:string;
 try{old=decodeURIComponent(location.hash.slice(1))}catch{return false}
 let path='';
 if(old==='repositories'||old==='attention'||old==='settings') path='/'+old;
 else if(/^(seat|session)\/[A-Za-z0-9_.-]+$/.test(old))path=sessionURL(old.slice(old.indexOf('/')+1));
 else if(/^repository\/[A-Za-z0-9_.-]+(?:\/[A-Za-z0-9_.-]+)?$/.test(old))path=repositoryURL(old.slice(11));
 if(!path)return false;
 location.replace(path+location.search);return true;
}
export default function Document(){
 const [data,setData]=useState<PageData|null>(null);
 useEffect(()=>{if(migrateBookmark())return;
 const el=document.getElementById('hd-data');if(el)setData(JSON.parse(el.textContent||'null'));
 },[]);
 if(data&&['login','setup','login/reset'].includes(data.route))return <SignIn setup={data.route==='setup'} reset={data.route==='login/reset'} oidc={!!(data as PageData & {oidc?:boolean}).oidc}/>;if(data)return <Board initial={data}/>;
 return <div suppressHydrationWarning dangerouslySetInnerHTML={{__html:'<!--HD_DOCUMENT-->'}}/>;
}
