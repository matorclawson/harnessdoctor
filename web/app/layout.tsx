import type { ReactNode } from 'react';
import './reset.css';
import './zeo-tokens.css';
import './zeo-components.css';
import './style.css';
import './controls.css';
import "./owner.css";
export const metadata={title:'Harnessdoctor · Session monitor',description:'Live operational state of coding harnesses',icons:{icon:'/mark.svg'}};
export default function Layout({children}:{children:ReactNode}){return <html lang="en" data-zeo-app="harnessdoctor"><body>{children}</body></html>}
